"""浏览器到 Go 的对位回归验证。

复走工作台「改变窗口起点 → 从波形附近定位 → 试听」的完整链路,每一步同时核对三层结果:

1. 浏览器层:按内嵌脚本(scope.js / audition.js)的坐标公式,从窗口 JSON 推出画格行;
2. Go 层:/captures 的 register、trace、coverage、audition 与 /lightbench 的窗口响应;
3. 独立层:直接解码扫描目录里的 strip.json 与 emulsion-*.png,重算标定、映射、
   覆盖、包络、PCM 与 WAV 字节,不经过任何待测接口。

cinder-a(24 格/秒 × 2000 行)与 vireo-b(25 格/秒 × 1920 行)原生采样率同为 48 kHz,
但同一媒体秒、同一画格标签在两卷上对应不同的原始声槽行。alignment-levels 用三对
观测坐实这种差异:只对上媒体秒数或只对上画格标签都不算对位成功,只有浏览器、
Go 接口与独立模型落到同一源扫描行才算。缺页边缘与窗口切换前后的观测一并纳入。
"""
import argparse
from array import array
import hashlib
import json
import math
from pathlib import Path
import re
import select
import struct
import subprocess
import tempfile
from urllib.error import HTTPError
from urllib.request import Request, urlopen
import zlib

REPO_ROOT = Path(__file__).resolve().parent.parent
TARGET_BINS = 256  # 与 internal/lightbench/envelope.go 的 targetBins 一致


def decode_gray_png(data):
    """把 8/16 位灰度 PNG 解码为 16 位灰阶行,8 位值按 Go 的 Gray16 换算乘 257。"""
    assert data[:8] == b'\x89PNG\r\n\x1a\n', 'expected PNG signature'
    pos, width, height, depth, idat = 8, None, None, None, bytearray()
    while pos < len(data):
        (length,) = struct.unpack_from('>I', data, pos)
        kind, body = data[pos + 4:pos + 8], data[pos + 8:pos + 8 + length]
        if kind == b'IHDR':
            width, height, depth, color, _, _, interlace = struct.unpack('>IIBBBBB', body)
            assert color == 0 and interlace == 0 and depth in (8, 16), 'expected native grayscale'
        elif kind == b'IDAT':
            idat += body
        elif kind == b'IEND':
            break
        pos += 12 + length
    raw = zlib.decompress(bytes(idat))
    bpp = 1 if depth == 8 else 2
    stride = width * bpp
    rows, prev, offset = [], bytearray(stride), 0
    for _ in range(height):
        filter_type = raw[offset]
        offset += 1
        line = bytearray(raw[offset:offset + stride])
        offset += stride
        if filter_type == 1:  # Sub
            for i in range(bpp, stride):
                line[i] = (line[i] + line[i - bpp]) & 0xFF
        elif filter_type == 2:  # Up
            for i in range(stride):
                line[i] = (line[i] + prev[i]) & 0xFF
        elif filter_type == 3:  # Average
            for i in range(stride):
                line[i] = (line[i] + (((line[i - bpp] if i >= bpp else 0) + prev[i]) >> 1)) & 0xFF
        elif filter_type == 4:  # Paeth
            for i in range(stride):
                a = line[i - bpp] if i >= bpp else 0
                b, c = prev[i], prev[i - bpp] if i >= bpp else 0
                p = a + b - c
                pa, pb, pc = abs(p - a), abs(p - b), abs(p - c)
                line[i] = (line[i] + (a if pa <= pb and pa <= pc else b if pb <= pc else c)) & 0xFF
        else:
            assert filter_type == 0, f'unknown PNG filter {filter_type}'
        if depth == 8:
            rows.append(array('H', (value * 257 for value in line)))
        else:
            rows.append(array('H', struct.unpack(f'>{width}H', line)))
        prev = line
    return width, height, depth, rows


def round_half_away(value):
    """Go math.Round:最接近的整数,半数向远离零方向舍入。"""
    return int(math.copysign(math.floor(abs(value) + 0.5), value))


class Reel:
    """从扫描目录直接重建的独立对位模型,不读取任何待测接口。"""

    def __init__(self, directory):
        directory = Path(directory)
        header = json.loads((directory / 'strip.json').read_text(encoding='utf-8'))
        self.name = header['name']
        self.width = header['width']
        self.rows = header['rows_per_frame']
        self.fps = header['fps']
        self.frames = header['frames']
        self.lead = header['lead_rows']
        self.lanes = [(lane['x0'], lane['x1']) for lane in header['lanes']]
        self.profiles = {p['id']: p for p in header['profiles']}
        self.rate = self.fps * self.rows
        self.sheets = {}
        for frame in range(self.frames):
            path = directory / f'emulsion-{frame:04d}.png'
            if not path.exists():
                continue
            data = path.read_bytes()
            width, height, depth, pixels = decode_gray_png(data)
            assert (width, height) == (self.width, self.rows), path
            self.sheets[frame] = (depth, hashlib.sha256(data).hexdigest(), pixels)

    def locate(self, picture):
        source = picture + self.lead
        if source < 0 or source >= self.rows * self.frames:
            return 'outside_capture', None
        address = (source // self.rows, source % self.rows)
        if address[0] not in self.sheets:
            return 'missing_sheet', address
        return 'readable', address

    def coverage(self, start, end):
        runs = []
        for picture in range(start * self.rows, end * self.rows):
            status, _ = self.locate(picture)
            if runs and runs[-1]['status'] == status:
                runs[-1]['picture_row_end'] = picture + 1
            else:
                runs.append({'picture_row_start': picture, 'picture_row_end': picture + 1, 'status': status})
        return runs

    def gauge(self, profile_id):
        profile = self.profiles[profile_id]
        lanes = []
        for x0, x1 in self.lanes:
            endpoints = []
            for kind in ('dark', 'clear'):
                patch = profile[kind]
                _, _, pixels = self.sheets[patch['frame']]
                total = 0
                for y in range(patch['rows']['x0'], patch['rows']['x1']):
                    total += sum(pixels[y][x0:x1])
                endpoints.append(total / ((x1 - x0) * (patch['rows']['x1'] - patch['rows']['x0'])))
            dark, clear = endpoints
            assert clear - dark >= 1024, (self.name, profile_id)
            lanes.append({'dark': dark, 'clear': clear})
        return {'profile': profile_id, 'lanes': lanes}

    def measure(self, frame, row, gauge):
        _, _, pixels = self.sheets[frame]
        gray, sample, clipped = [], [], []
        for lane, (x0, x1) in enumerate(self.lanes):
            mean = sum(pixels[row][x0:x1]) / (x1 - x0)
            ref = gauge['lanes'][lane]
            unit = (mean - ref['dark']) / (ref['clear'] - ref['dark'])
            clipped.append(unit < 0 or unit > 1)
            unit = min(1.0, max(0.0, unit))
            gray.append(mean)
            sample.append(round_half_away((2 * unit - 1) * 32767))
        return gray, sample, clipped

    def mapping(self, frame, row):
        picture = frame * self.rows + row
        status, address = self.locate(picture)
        result = {'picture_row': picture, 'rate': self.rate, 'lead_rows': self.lead, 'status': status}
        if address is not None:
            result['source'] = {'frame': address[0], 'row': address[1]}
        return result

    def trace(self, frame, row, gauge):
        status, address = self.locate(frame * self.rows + row)
        value = {'status': status, 'gray': [0.0, 0.0], 'sample': [0, 0], 'clipped': [False, False]}
        if address is not None:
            value['source'] = {'frame': address[0], 'row': address[1]}
        if status == 'readable':
            gray, sample, clipped = self.measure(address[0], address[1], gauge)
            value.update(gray=gray, sample=sample, clipped=clipped)
        return value

    def pcm_window(self, start, end, gauge):
        samples = []
        for picture in range(start * self.rows, end * self.rows):
            status, address = self.locate(picture)
            if status == 'readable':
                _, sample, _ = self.measure(address[0], address[1], gauge)
                samples.extend(sample)
            else:
                samples.extend((0, 0))
        return samples

    def wav_bytes(self, start, end, gauge):
        body = struct.pack(f'<{2 * (end - start) * self.rows}h', *self.pcm_window(start, end, gauge))
        header = (
            b'RIFF' + struct.pack('<I', 44 + len(body) - 8) + b'WAVEfmt '
            + struct.pack('<IHHIIHH', 16, 1, 2, self.rate, self.rate * 4, 4, 16)
            + b'data' + struct.pack('<I', len(body))
        )
        return header + body

    def envelope(self, start, end, gauge):
        origin = start * self.rows
        length = (end - start) * self.rows
        count = min(length, TARGET_BINS)
        coverage, samples = self.coverage(start, end), self.pcm_window(start, end, gauge)
        bins, run = [], 0
        for index in range(count):
            first, last = origin + index * length // count, origin + (index + 1) * length // count
            bin_ = {'start': first, 'end': last, 'readable': 0, 'min': [0, 0], 'max': [0, 0]}
            for row in range(first, last):
                while row >= coverage[run]['picture_row_end']:
                    run += 1
                if coverage[run]['status'] != 'readable':
                    continue
                offset = (row - origin) * 2
                for channel in range(2):
                    sample = samples[offset + channel]
                    if bin_['readable'] == 0:
                        bin_['min'][channel] = bin_['max'][channel] = sample
                    else:
                        bin_['min'][channel] = min(bin_['min'][channel], sample)
                        bin_['max'][channel] = max(bin_['max'][channel], sample)
                bin_['readable'] += 1
            bins.append(bin_)
        return bins


def frame_states(reel, start, end):
    """按画格汇总覆盖计数与扫描页摘要,对应 /lightbench 窗口 JSON 的 frames 列表。"""
    states = []
    for frame in range(start, end):
        state = {'frame': frame, 'depth': 0, 'readable': 0, 'missing': 0, 'outside': 0}
        if frame in reel.sheets:
            depth, digest, _ = reel.sheets[frame]
            state.update(depth=depth, source_sha256=digest)
        first, last = frame * reel.rows, (frame + 1) * reel.rows
        for run in reel.coverage(start, end):
            count = max(0, min(run['picture_row_end'], last) - max(run['picture_row_start'], first))
            state[{'readable': 'readable', 'missing_sheet': 'missing',
                   'outside_capture': 'outside'}[run['status']]] += count
        states.append(state)
    return states


class Browser:
    """复刻内嵌脚本坐标公式的工作台行为,公式由 browser-math-contract 用例锚定。"""

    def __init__(self, window_json, canvas_width):
        self.data = window_json
        self.rows = window_json['rows_per_frame']
        self.rate = window_json['rate']
        self.canvas_width = canvas_width
        self.first = window_json['window']['start'] * self.rows
        self.length = (window_json['window']['end'] - window_json['window']['start']) * self.rows

    def waveform_click(self, pixel):
        # scope.js:fraction 取自画布矩形,定位到窗口内画格行
        fraction = max(0.0, min(1.0, pixel / self.canvas_width))
        absolute = self.first + min(self.length - 1, math.floor(fraction * self.length))
        return absolute // self.rows, absolute % self.rows

    def coverage_button(self, index):
        # scope.js:覆盖区段按钮定位到区段起点
        absolute = self.data['coverage'][index]['picture_row_start']
        return absolute // self.rows, absolute % self.rows

    def audition_select(self, frame, row):
        # audition.js:试听以窗口起点为零点,探针换算为媒体秒
        selected = (frame - self.data['window']['start']) * self.rows + row
        return selected, selected / self.rate

    def playback_row(self, current_time):
        # audition.js:播放位置换算回画格行时钟
        return self.first + math.floor(current_time * self.rate + 0.5)


def click_pixel_for_row(browser, picture):
    """在目标行附近寻找恰好落在该行的画布像素,如同操作员微调指针。"""
    offset = picture - browser.first
    for pixel in range(max(0, offset - 2), min(browser.canvas_width - 1, offset + 2) + 1):
        frame, row = browser.waveform_click(pixel)
        if frame * browser.rows + row == picture:
            return pixel
    raise AssertionError(f'画布像素无法落在 {picture} 行')


def http_get(base, path, expected=200):
    try:
        response = urlopen(Request(base + path), timeout=8)
    except HTTPError as error:
        response = error
    with response:
        assert response.status == expected, (path, response.status, expected)
        data = response.read()
        return json.loads(data) if response.headers.get_content_type() == 'application/json' else data


def case_browser_math_contract(base, scans):
    """锁定 Python 复刻与内嵌脚本坐标公式的一致,公式改动必须同步更新本套件。"""
    scripts = REPO_ROOT / 'internal/lightbench/assets/scripts'
    scope = re.sub(r'\s+', ' ', (scripts / 'scope.js').read_text(encoding='utf-8'))
    audition = re.sub(r'\s+', ' ', (scripts / 'audition.js').read_text(encoding='utf-8'))
    anchors = [
        (scope, 'locate(first() + Math.min(length() - 1, Math.floor(fraction(event, canvas) * length())))'),
        (scope, 'onPosition(Math.floor(absolute / data.rows_per_frame), absolute % data.rows_per_frame)'),
        (scope, "button.addEventListener('click', () => locate(run.picture_row_start))"),
        (audition, 'selected = (frame - data.window.start) * data.rows_per_frame + row'),
        (audition, 'media.currentTime = selected / data.rate'),
        (audition, 'onTime(data.window.start * data.rows_per_frame + Math.round(media.currentTime * data.rate))'),
    ]
    for text, formula in anchors:
        assert formula in text, formula
    return {'anchored_formulas': len(anchors)}


def case_window_rebase(base, scans):
    """改变窗口起点后,窗口 JSON 仍与独立模型逐项一致,包络与画格列表随原点平移。"""
    observed = {}
    for name in ('cinder-a', 'vireo-b'):
        reel = Reel(scans / name)
        gauge = reel.gauge('bench')
        assert reel.rate == 48000
        # 独立模型锚点:样卷生成器约定的标定常数,与基线复走核对过的生产读数一致
        assert gauge == {'profile': 'bench', 'lanes': [
            {'dark': 6000.0, 'clear': 55000.0}, {'dark': 8200.0, 'clear': 50200.0}]}
        windows = {}
        for start, end in ((0, 7), (1, 6)):
            data = http_get(base, f'/lightbench/{name}/window?start={start}&end={end}&profile=bench')
            assert data['window'] == {'start': start, 'end': end}
            assert data['rate'] == 48000 and data['rows_per_frame'] == reel.rows
            assert data['profile'] == gauge
            assert data['coverage'] == reel.coverage(start, end)
            assert data['envelope'] == reel.envelope(start, end, gauge)
            assert data['frames'] == frame_states(reel, start, end)
            windows[(start, end)] = data
        initial, switched = windows[(0, 7)], windows[(1, 6)]
        # 改窗把包络原点、画格列表与覆盖区间整体平移一格
        assert switched['envelope'][0]['start'] == reel.rows
        assert switched['frames'][0]['frame'] == 1
        assert switched['coverage'][0]['picture_row_start'] == reel.rows
        assert initial['coverage'][0]['picture_row_start'] == 0
        observed[name] = {
            'rows_per_frame': reel.rows,
            'envelope_bins': len(switched['envelope']),
            'frames_after_rebase': [frame['frame'] for frame in switched['frames']],
            'first_run_after_rebase': switched['coverage'][0]['status'],
        }
    # 两卷同为 48 kHz,但每格行数不同:同一媒体秒对应不同画格行
    assert observed['cinder-a']['rows_per_frame'] != observed['vireo-b']['rows_per_frame']
    return observed


def case_waveform_gap_probes(base, scans):
    """从波形点击与覆盖区段按钮定位探针,逐行核对缺页与卷界边缘的 Go 读数。"""
    plans = {
        'cinder-a': {'window': (1, 6), 'pictures': [2000, 3769, 3770, 5769, 5770, 11999],
                     'outside': [13769, 13770, 13999]},
        'vireo-b': {'window': (1, 6), 'pictures': [1920, 5894, 5895, 7814, 7815, 11519],
                    'outside': [0, 134, 135]},
    }
    observed = {}
    for name, plan in plans.items():
        reel = Reel(scans / name)
        gauge = reel.gauge('bench')
        if name == 'cinder-a':
            # 独立模型锚点:与基线复走核对过的生产读数一致
            anchor = reel.trace(0, 400, gauge)
            assert anchor['source'] == {'frame': 0, 'row': 630}
            assert anchor['gray'] == [15187.5, 23950.0] and anchor['sample'] == [-20479, -8192]
        probes = []

        def check(frame, row):
            trace = http_get(base, f'/captures/{name}/trace?frame={frame}&row={row}&profile=bench')
            assert trace == reel.trace(frame, row, gauge)
            mapping = http_get(base, f'/captures/{name}/register?frame={frame}&row={row}')
            assert mapping == reel.mapping(frame, row)
            return trace

        start, end = plan['window']
        data = http_get(base, f'/lightbench/{name}/window?start={start}&end={end}&profile=bench')
        browser = Browser(data, (end - start) * reel.rows)  # 1 像素 = 1 画格行
        for picture in plan['pictures']:
            frame, row = browser.waveform_click(click_pixel_for_row(browser, picture))
            assert frame * reel.rows + row == picture
            trace = check(frame, row)
            if trace['status'] == 'readable':
                bin_ = next(b for b in data['envelope'] if b['start'] <= picture < b['end'])
                assert bin_['readable'] > 0
                for channel in range(2):
                    assert bin_['min'][channel] <= trace['sample'][channel] <= bin_['max'][channel]
            probes.append({'picture_row': picture, 'status': trace['status'], 'source': trace.get('source')})
        # 窄画布:浏览器按画布比例取整,落行仍须通过 Go 与独立模型核对
        narrow = Browser(data, 640)
        for pixel in (0, 200, 639, 640):
            frame, row = narrow.waveform_click(pixel)
            check(frame, row)
        # 覆盖区段按钮定位到区段起点
        for index, run in enumerate(data['coverage']):
            frame, row = browser.coverage_button(index)
            assert frame * reel.rows + row == run['picture_row_start']
            check(frame, row)
        # 卷界外探针:正偏移卷的尾部、负偏移卷的头部
        data = http_get(base, f'/lightbench/{name}/window?start=0&end=7&profile=bench')
        browser = Browser(data, 7 * reel.rows)
        for picture in plan['outside']:
            frame, row = browser.waveform_click(click_pixel_for_row(browser, picture))
            assert frame * reel.rows + row == picture
            trace = check(frame, row)
            probes.append({'picture_row': picture, 'status': trace['status'], 'source': trace.get('source')})
        observed[name] = probes
    return observed


def case_audition_playback(base, scans):
    """试听 WAV 全字节与独立模型一致;浏览器播放定位与窗切换后的重定基正确。"""
    plans = {
        'cinder-a': {'profile': 'bench', 'probes': [(1, 1769), (1, 1770), (2, 1769), (2, 1770)],
                     'silence': (1770, 3770)},
        'vireo-b': {'profile': 'soft', 'probes': [(3, 134), (3, 135), (4, 134), (4, 135)],
                    'silence': (3975, 5895)},
    }
    observed = {}
    for name, plan in plans.items():
        reel = Reel(scans / name)
        gauge = reel.gauge(plan['profile'])
        data = http_get(base, f'/lightbench/{name}/window?start=1&end=6&profile={plan["profile"]}')
        browser = Browser(data, 640)
        wav = http_get(base, f'/captures/{name}/audition?start=1&end=6&profile={plan["profile"]}')
        assert wav == reel.wav_bytes(1, 6, gauge)
        # 缺页区间在 WAV 中补零
        first, last = plan['silence']
        assert wav[44 + 4 * first:44 + 4 * last] == bytes(4 * (last - first))
        checks = []
        for frame, row in plan['probes']:
            selected, current_time = browser.audition_select(frame, row)
            picture = frame * reel.rows + row
            assert browser.playback_row(current_time) == picture
            sample = struct.unpack_from('<hh', wav, 44 + 4 * selected)
            trace = http_get(base, f'/captures/{name}/trace?frame={frame}&row={row}&profile={plan["profile"]}')
            assert list(sample) == trace['sample'] == reel.trace(frame, row, gauge)['sample']
            checks.append({'frame': frame, 'row': row, 'media_offset': selected,
                           'sample': list(sample), 'status': trace['status']})
        observed[name] = {'wav_bytes': len(wav), 'probes': checks}
    # 窗切换不改变声槽内容:两个窗口重叠区的 WAV 字节一致
    for name in ('cinder-a', 'vireo-b'):
        reel = Reel(scans / name)
        gauge = reel.gauge('bench')
        initial = http_get(base, f'/captures/{name}/audition?start=0&end=7&profile=bench')
        switched = http_get(base, f'/captures/{name}/audition?start=1&end=6&profile=bench')
        assert initial == reel.wav_bytes(0, 7, gauge)
        assert switched == reel.wav_bytes(1, 6, gauge)
        shift = reel.rows * 4
        assert initial[44 + shift:44 + shift + len(switched) - 44] == switched[44:]
        observed[name]['overlap_frames'] = (len(switched) - 44) // 4
    return observed


def case_alignment_levels(base, scans):
    """区分三种对位:只对上媒体秒数、只对上画格标签、真正对到同一原始声槽行。"""
    reels = {name: Reel(scans / name) for name in ('cinder-a', 'vireo-b')}
    gauges = {name: reels[name].gauge('bench') for name in reels}
    assert reels['cinder-a'].rate == reels['vireo-b'].rate == 48000
    assert reels['cinder-a'].rows != reels['vireo-b'].rows

    def register(name, frame, row):
        observed = http_get(base, f'/captures/{name}/register?frame={frame}&row={row}')
        assert observed == reels[name].mapping(frame, row)
        return observed

    # 层级一 · 只对上媒体秒数:同一采样序号(0.2 秒),画格标签与源声槽行都不同
    index = 9600
    positions = {name: (index // reel.rows, index % reel.rows) for name, reel in reels.items()}
    assert positions['cinder-a'] != positions['vireo-b']
    cinder = register('cinder-a', *positions['cinder-a'])
    vireo = register('vireo-b', *positions['vireo-b'])
    assert cinder['picture_row'] == vireo['picture_row'] == index
    assert cinder['source'] != vireo['source']
    seconds_only = {'media_index': index, 'cinder-a': cinder['source'], 'vireo-b': vireo['source']}

    # 层级二 · 只对上画格标签:同一 (frame,row),媒体秒与源声槽行都不同
    frame, row = 4, 1600
    cinder = register('cinder-a', frame, row)
    vireo = register('vireo-b', frame, row)
    assert cinder['picture_row'] != vireo['picture_row']
    assert cinder['source'] != vireo['source']
    label_only = {'frame': frame, 'row': row, 'cinder-a': cinder['source'], 'vireo-b': vireo['source']}

    # 层级三 · 同一原始声槽行:改窗前后浏览器定位、Go 读数与独立模型三方一致
    groove = {}
    for name, (frame, row) in (('cinder-a', (4, 1600)), ('vireo-b', (5, 0))):
        reel, gauge = reels[name], gauges[name]
        expected = reel.mapping(frame, row)
        assert expected['status'] == 'readable'
        offsets = []
        for start, end in ((0, 7), (1, 6)):
            data = http_get(base, f'/lightbench/{name}/window?start={start}&end={end}&profile=bench')
            browser = Browser(data, (end - start) * reel.rows)
            frame_at, row_at = browser.waveform_click(click_pixel_for_row(browser, frame * reel.rows + row))
            assert (frame_at, row_at) == (frame, row)
            trace = http_get(base, f'/captures/{name}/trace?frame={frame}&row={row}&profile=bench')
            assert trace == reel.trace(frame, row, gauge)
            assert trace['source'] == expected['source']
            selected, current_time = browser.audition_select(frame, row)
            assert browser.playback_row(current_time) == frame * reel.rows + row
            wav = http_get(base, f'/captures/{name}/audition?start={start}&end={end}&profile=bench')
            assert list(struct.unpack_from('<hh', wav, 44 + 4 * selected)) == trace['sample']
            offsets.append(selected)
        # 改窗后媒体偏移不同,但源声槽行与采样不变;源行直接取自扫描页像素
        assert offsets[0] != offsets[1]
        source = expected['source']
        _, pcm, _ = reel.measure(source['frame'], source['row'], gauge)
        assert pcm == trace['sample']
        groove[name] = {'source': source, 'sample': trace['sample'], 'media_offsets': offsets,
                        'sheet_depth': reel.sheets[source['frame']][0]}
    return {'seconds_only': seconds_only, 'label_only': label_only, 'groove_aligned': groove}


CASES = {
    'browser-math-contract': case_browser_math_contract,
    'window-rebase': case_window_rebase,
    'waveform-gap-probes': case_waveform_gap_probes,
    'audition-playback': case_audition_playback,
    'alignment-levels': case_alignment_levels,
}


def main():
    cli = argparse.ArgumentParser(description=__doc__)
    cli.add_argument('case', choices=['all', *CASES])
    args = cli.parse_args()
    with tempfile.TemporaryDirectory(prefix='emberstripe-parity-') as tmp:
        root = Path(tmp)
        binary = root / 'emberstripe'
        scans, parcels = root / 'scans', root / 'parcels'
        subprocess.run(['go', 'build', '-o', binary, './cmd/emberstripe'], check=True, timeout=35, cwd=REPO_ROOT)
        subprocess.run(['go', 'run', './cmd/samples', '-out', scans], check=True, timeout=35, cwd=REPO_ROOT)
        with subprocess.Popen([binary, '-addr', '127.0.0.1:0', '-scans', scans, '-parcels', parcels],
                              stderr=subprocess.PIPE, text=True) as server:
            try:
                readable, _, _ = select.select([server.stderr], [], [], 8)
                assert readable, 'station did not start'
                line = server.stderr.readline()
                endpoint = re.search(r'listening on (127\.0\.0\.1:[0-9]+)$', line)
                assert endpoint, line
                base = 'http://' + endpoint[1]
                names = list(CASES) if args.case == 'all' else [args.case]
                for name in names:
                    print(json.dumps({'case': name, 'observed': CASES[name](base, scans)}, ensure_ascii=False))
            finally:
                server.terminate()
                try:
                    server.wait(timeout=7)
                except subprocess.TimeoutExpired:
                    server.kill()
                    server.wait()


if __name__ == '__main__':
    main()
