"""Run the station against synthetic scanner strips using its HTTP interface."""
import argparse
import hashlib
import io
import json
from pathlib import Path
import re
import select
import struct
import subprocess
import sys
import tempfile
from urllib.error import HTTPError
from urllib.request import Request, urlopen
import wave
import zipfile

sys.path.insert(0, str(Path(__file__).resolve().parent))
import flac_decode

FIXTURES = Path(__file__).resolve().parent / 'fixtures'


def wav_data(payload):
    """Return the PCM payload of a canonical 44-byte WAVE file."""
    assert payload[:4] == b'RIFF' and payload[8:12] == b'WAVE' and payload[36:40] == b'data'
    assert int.from_bytes(payload[40:44], 'little') == len(payload) - 44
    return payload[44:]


def workflow(base, name, parcels):
    capture = '/captures/cinder-a/'

    def request(path, expected=200, method='GET'):
        try:
            response = urlopen(Request(base + path, method=method), timeout=8)
        except HTTPError as error:
            response = error
        with response:
            assert response.status == expected, (path, response.status, expected)
            data = response.read()
            return json.loads(data) if response.headers.get_content_type() == 'application/json' else data

    def get(action, expected=200):
        return request(capture + action, expected)

    def release(window='start=1&end=4&profile=soft'):
        return request(capture+'release?'+window, 201, 'POST')

    def parcel(receipt):
        return request('/parcels/'+receipt['id'])

    if name == 'intake':
        assert request('/captures') == ['cinder-a', 'vireo-b']
        head = get('header')
        assert head['sample_rate'] == 48000
        assert head['available'] == [0, 1, 3, 4, 5, 6]
        assert head['depths']['4'] == 8 and head['depths']['3'] == 16
        request('/captures/nope/header', 404)
        return {'available': head['available'], 'rate': head['sample_rate']}
    if name == 'calibration':
        gauge = get('calibration?profile=bench')
        assert gauge['lanes'] == [{'dark': 6000, 'clear': 55000}, {'dark': 8200, 'clear': 50200}]
        for profile in ('flat', 'absent', 'nope'):
            get('calibration?profile='+profile, 400)
        return gauge
    if name == 'register':
        missing = get('register?frame=1&row=1770')
        assert missing['source'] == {'frame': 2, 'row': 0} and missing['status'] == 'missing_sheet'
        leading = request('/captures/vireo-b/register?frame=0&row=134')
        assert leading['status'] == 'outside_capture' and 'source' not in leading
        get('register?frame=0&row=2000', 400)
        return missing
    if name == 'coverage':
        runs = get('coverage?start=1&end=4')
        assert [(r['picture_row_start'], r['picture_row_end'], r['status']) for r in runs] == [
            (2000, 3770, 'readable'), (3770, 5770, 'missing_sheet'), (5770, 8000, 'readable')]
        get('coverage?start=4&end=4', 400)
        return runs
    if name == 'trace':
        probe = get('trace?frame=0&row=400')
        assert probe['source'] == {'frame': 0, 'row': 630} and probe['sample'][0] != probe['sample'][1]
        assert get('trace?frame=2&row=0')['sample'] == [0, 0]
        get('trace?frame=7&row=0', 400)
        return probe
    if name == 'audition':
        data = get('audition?start=1&end=4')
        with wave.open(io.BytesIO(data)) as audio:
            assert (audio.getnchannels(), audio.getsampwidth(), audio.getframerate(), audio.getnframes()) == (2, 2, 48000, 6000)
            audio.setpos(1769)
            actual = struct.unpack('<hh', audio.readframes(1))
            assert list(actual) == get('trace?frame=1&row=1769')['sample']
            assert audio.readframes(2000) == bytes(8000)
            assert audio.readframes(12) != bytes(48)
        get('audition?start=0&end=8', 400)
        return {'stereo_frames': 6000, 'missing_frames': 2000}
    if name == 'compare':
        result = get('compare?start=1&end=4&profile=bench&against=soft')
        assert result['difference']['compared_frames'] == 4000
        assert min(result['difference']['changed_samples']) > 0
        assert result['right_clipped'] != result['left_clipped']
        get('compare?start=1&end=4&against=bench', 400)
        return result['difference']
    if name == 'overlay':
        a = get('overlay?frame=2')
        b = get('overlay?frame=2&profile=soft')
        assert a[:8] == b'\x89PNG\r\n\x1a\n' and struct.unpack('>II', a[16:24]) == (160, 2000)
        assert a != b
        get('overlay?frame=-1', 400)
        return {'width': 160, 'rows': 2000, 'profile_changes_pixels': True}
    if name == 'release':
        receipt = release()
        assert release()['id'] == receipt['id']
        data = parcel(receipt)
        assert hashlib.sha256(data).hexdigest() == receipt['id']
        with zipfile.ZipFile(io.BytesIO(data)) as archive:
            assert sorted(archive.namelist()) == ['register.json', 'sound.flac']
            media = archive.read('sound.flac')
            table = json.loads(archive.read('register.json'))
            assert table['pictures'][1] == {'frame': 2, 'sample_start': 2000}
        assert table['version'] == 2 and table['media'] == 'sound.flac'
        # The frozen FLAC must decode to the very same WAV audition bytes.
        decoded = flac_decode.decode(media)
        assert decoded['rate'] == 48000 and decoded['frames'] == 6000
        assert flac_decode.pcm_bytes(decoded['samples']) == wav_data(get('audition?start=1&end=4&profile=soft'))
        assert 'wave' not in receipt and receipt['media']['sample_frames'] == 6000
        request(capture+'release?start=1&end=4&profile=absent', 400, 'POST')
        return {'parcel': receipt['id'], 'frame_2': table['pictures'][1], 'bytes': receipt['bytes']}
    if name == 'verify':
        receipt = release()
        path = '/parcels/'+receipt['id']+'/verify'
        checked = request(path)
        assert checked == receipt
        names = {check['name'] for check in checked['checks']}
        assert {'archive', 'encoding', 'content', 'frames', 'clock'} <= names
        blob = parcels / (receipt['id']+'.zip')
        original = blob.read_bytes()
        corrupt = bytearray(original)
        corrupt[len(corrupt) // 2] ^= 1
        blob.write_bytes(corrupt)
        request(path, 409)
        request('/parcels/'+'f'*64+'/verify', 404)
        blob.write_bytes(original)
        assert request(path) == receipt
        return {'verified_frames': checked['media']['sample_frames'], 'tamper_status': 409}
    if name == 'flac-identity':
        receipt = release('start=1&end=4&profile=bench')
        data = parcel(receipt)
        with zipfile.ZipFile(io.BytesIO(data)) as archive:
            media = archive.read('sound.flac')
            table = json.loads(archive.read('register.json'))
        decoded = flac_decode.decode(media)
        content = hashlib.sha256(flac_decode.pcm_bytes(decoded['samples'])).hexdigest()
        # Encoding identity covers the archived FLAC bytes; content identity
        # covers the decoded PCM and is independent of how it was compressed.
        assert table['identity']['encoding_sha256'] == hashlib.sha256(media).hexdigest() == receipt['audio']['encoding_sha256']
        assert table['identity']['content_sha256'] == content == receipt['audio']['content_sha256']
        assert table['identity']['sample_frames'] == decoded['frames'] == 6000
        assert content == hashlib.sha256(wav_data(get('audition?start=1&end=4&profile=bench'))).hexdigest()
        # A WAV re-encoding of the same samples shares the content identity but
        # not the encoding identity.
        with wave.open(io.BytesIO(get('audition?start=1&end=4&profile=bench'))) as wav:
            wav_bytes = wav.readframes(wav.getnframes())
        assert hashlib.sha256(wav_bytes).hexdigest() != table['identity']['encoding_sha256']
        return {'encoding': table['identity']['encoding_sha256'][:12], 'content': content[:12], 'frames': decoded['frames']}
    if name == 'flac-frames':
        # A window with a middle gap, a nonzero start, and readable zero samples.
        receipt = release('start=1&end=4&profile=bench')
        data = parcel(receipt)
        with zipfile.ZipFile(io.BytesIO(data)) as archive:
            media = archive.read('sound.flac')
            table = json.loads(archive.read('register.json'))
        decoded = flac_decode.decode(media)
        starts = [span['start'] for span in decoded['spans']]
        assert starts[:1] == [42] and starts[1:] == [span['end'] for span in decoded['spans'][:-1]]
        assert [hashlib.sha256(media[span['start']:span['end']]).hexdigest() for span in decoded['spans']] == table['media_frames']
        aud = get('audition?start=1&end=4&profile=bench')
        assert flac_decode.pcm_bytes(decoded['samples']) == wav_data(aud)
        # Per-picture-frame content digests index the decoded stream 1:1.
        rows = table['rows_per_frame']
        content = flac_decode.pcm_bytes(decoded['samples'])
        want = [hashlib.sha256(content[f*rows*4:(f+1)*rows*4]).hexdigest() for f in range(3)]
        assert want == table['content_frames']
        # Readable zero samples are preserved, not mistaken for gaps.
        zero = get('trace?frame=1&row=169&profile=bench')
        assert zero['status'] == 'readable' and zero['sample'] == [0, 0]
        index = 169 * 2
        assert decoded['samples'][index:index+2] == [0, 0]
        # Middle gap zeros are real zeros on the clock, and start offsets map.
        gap = get('coverage?start=1&end=4')
        assert gap[1]['status'] == 'missing_sheet'
        assert decoded['samples'][1770*2:1770*2+2] == [0, 0]
        assert table['pictures'][0]['sample_start'] == 0 and table['pictures'][1]['sample_start'] == rows
        # Publish the same window a second time: the archive, every encoded
        # frame digest, and every decoded sample must repeat exactly.
        repeat = release('start=1&end=4&profile=bench')
        assert repeat['id'] == receipt['id']
        assert request('/parcels/'+repeat['id']) == data
        assert repeat['audio'] == receipt['audio'] and repeat['index']['media_frames'] == table['media_frames']
        assert flac_decode.decode(media)['samples'] == decoded['samples']
        return {'flac_frames': len(decoded['spans']), 'picture_frames': len(table['content_frames']),
                'readable_zero': zero['sample'], 'republished': repeat['id']}
    if name == 'legacy-parcel':
        # A parcel written by the earlier WAV release path must verify byte for
        # byte and still decode to the same samples, without being rewritten.
        legacy = FIXTURES / 'legacy-cinder-a-1-4-soft.zip'
        blob = legacy.read_bytes()
        ident = hashlib.sha256(blob).hexdigest()
        target = parcels / (ident+'.zip')
        target.write_bytes(blob)
        verified = request('/parcels/'+ident+'/verify')
        assert verified['id'] == ident == verified['archive_sha256']
        assert verified['index']['version'] == 1 and 'media' not in verified
        assert verified['wave'] == {'rate': 48000, 'sample_frames': 6000, 'channels': 2}
        with zipfile.ZipFile(io.BytesIO(blob)) as archive:
            assert sorted(archive.namelist()) == ['register.json', 'sound.wav']
            assert hashlib.sha256(archive.read('sound.wav')).hexdigest() == verified['audio']['encoding_sha256']
        assert request('/parcels/'+ident) == blob
        # The WAV preview path is unchanged for the same window.
        with wave.open(io.BytesIO(get('audition?start=1&end=4&profile=soft'))) as wav:
            preview = wav.readframes(wav.getnframes())
        with zipfile.ZipFile(io.BytesIO(blob)) as archive:
            stored = archive.read('sound.wav')
            assert stored[44:] == preview
        return {'legacy': ident, 'version': 1, 'wave_frames': 6000}
    if name == 'workbench':
        first = request('/').decode()
        assert 'data-reel="cinder-a"' in first and '画格探针' in first
        second = request('/lightbench/vireo-b').decode()
        assert 'data-reel="vireo-b"' in second and '声画偏移 -135 行' in second
        assert '不可用' in second and '/light-assets/scripts/main.js' in second
        request('/lightbench/unknown', 404)
        return {'reels': ['cinder-a', 'vireo-b'], 'unusable_profiles_visible': True}
    if name == 'window-inspection':
        path = '/lightbench/cinder-a/window?start=1&end=4&profile=bench'
        data = request(path)
        assert data['coverage'] == get('coverage?start=1&end=4')
        assert data['rate'] == 48000 and data['rows_per_frame'] == 2000
        assert [(frame['depth'], frame['readable'], frame['missing']) for frame in data['frames']] == [
            (16, 1770, 230), (0, 230, 1770), (16, 2000, 0)]
        bins = data['envelope']
        assert bins[0]['start'] == 2000 and bins[-1]['end'] == 8000
        assert sum(item['readable'] for item in bins) == 4000
        assert any(item['readable'] == 0 for item in bins)
        assert any(0 < item['readable'] < item['end'] - item['start'] for item in bins)
        assert any(item['min'] != item['max'] for item in bins if item['readable'])
        request(path.replace('profile=bench', 'profile=absent'), 422)
        request(path.replace('end=4', 'end=1'), 400)
        return {'coverage_runs': len(data['coverage']), 'readable_rows': 4000, 'envelope_bins': len(bins)}
    if name == 'strip-projection':
        prefix = '/lightbench/cinder-a/strip?frame='
        original = request(prefix+'1')
        mixed_depth = request(prefix+'4')
        assert original[:8] == b'\x89PNG\r\n\x1a\n' and struct.unpack('>II', original[16:24]) == (768, 64)
        assert original != mixed_depth
        request(prefix+'2', 404)
        request(prefix+'7', 400)
        return {'projection': '768×64', 'missing_status': 404}
    raise ValueError(name)


def main():
    names = (
        'intake calibration register coverage trace audition compare overlay release verify '
        'flac-identity flac-frames legacy-parcel '
        'workbench window-inspection strip-projection'
    ).split()
    cli = argparse.ArgumentParser(description=__doc__)
    cli.add_argument('workflow', choices=['all', *names])
    args = cli.parse_args()
    with tempfile.TemporaryDirectory(prefix='emberstripe-') as tmp:
        root = Path(tmp)
        binary = root / 'emberstripe'
        scans, parcels = root/'scans', root/'parcels'
        subprocess.run(['go', 'build', '-o', binary, './cmd/emberstripe'], check=True, timeout=35)
        subprocess.run(['go', 'run', './cmd/samples', '-out', scans], check=True, timeout=35)
        with subprocess.Popen([binary, '-addr', '127.0.0.1:0', '-scans', scans, '-parcels', parcels], stderr=subprocess.PIPE, text=True) as server:
            try:
                readable, _, _ = select.select([server.stderr], [], [], 8)
                assert readable, 'station did not start'
                line = server.stderr.readline()
                endpoint = re.search(r'listening on (127\.0\.0\.1:[0-9]+)$', line)
                assert endpoint, line
                for name in names if args.workflow == 'all' else [args.workflow]:
                    print(json.dumps({'workflow': name, 'observed': workflow('http://'+endpoint[1], name, parcels)}, ensure_ascii=False))
            finally:
                server.terminate()
                try:
                    server.wait(timeout=7)
                except subprocess.TimeoutExpired:
                    server.kill()
                    server.wait()


if __name__ == '__main__':
    main()
