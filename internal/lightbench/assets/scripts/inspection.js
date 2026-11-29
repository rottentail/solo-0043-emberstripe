import { benchURL, compactNumber, request } from './client.js';
import { context } from './canvas.js';

const verdictText = {
  supported: '支持差异（剩余参考有效）',
  empty_reference: '参考不足，送回实物复查',
  low_contrast: '对比度不足，送回实物复查',
};
const kindText = { dark: '暗场', clear: '亮场' };

export function inspection(root) {
  const entry = root.querySelector('#inspection-entry');
  const panel = root.querySelector('#inspection-panel');
  const status = root.querySelector('#inspection-status');
  const references = root.querySelector('#inspection-references');
  const image = root.querySelector('#inspection-image');
  const imageStatus = root.querySelector('#inspection-image-status');
  const canvas = root.querySelector('#inspection-canvas');
  const form = root.querySelector('#inspection-form');
  const result = root.querySelector('#inspection-result');
  const clearButton = root.querySelector('#inspection-clear');
  const closeButton = root.querySelector('#inspection-close');
  const auditionButton = root.querySelector('#inspection-audition-button');
  const media = root.querySelector('#inspection-media');
  const auditionStatus = root.querySelector('#inspection-audition-status');

  let windowData, card, sheetFrame, circle, dragging, pending;
  let probe = { frame: 0, row: 0 };

  function setStatus(text, isError = false) {
    status.textContent = text;
    status.classList.toggle('error', isError);
  }

  function pointerFraction(event) {
    const rect = canvas.getBoundingClientRect();
    return Math.max(0, Math.min(1, (event.clientX - rect.left) / rect.width));
  }

  function laneSetFromFraction(f) {
    const lanes = [false, false];
    if (!card) return lanes;
    const left0 = card.lanes[0].x0;
    const right1 = card.lanes[1].x1;
    const position = left0 + f * (right1 - left0);
    if (position < card.lanes[0].x1) lanes[0] = true;
    else if (position >= card.lanes[1].x0) lanes[1] = true;
    else lanes[0] = lanes[1] = true; // the inter-lane gap touches both bands
    return lanes;
  }

  function laneLabel(lanes) {
    if (lanes[0] && lanes[1]) return '两个槽';
    return lanes[0] ? '仅左槽' : '仅右槽';
  }

  function rowAt(f) {
    return Math.round(f * windowData.rows_per_frame);
  }

  function drawCircle() {
    const { paint, width, height } = context(canvas);
    paint.clearRect(0, 0, width, height);
    if (!circle) return;
    paint.fillStyle = 'rgba(157, 62, 41, .22)';
    paint.strokeStyle = '#9d3e29';
    paint.lineWidth = 1.5;
    paint.fillRect(circle.x0, 0, circle.x1 - circle.x0, height);
    paint.strokeRect(circle.x0 + .5, .5, circle.x1 - circle.x0 - 1, height - 1);
  }

  function syncForm() {
    if (!circle) {
      form.elements.start.value = '';
      form.elements.end.value = '';
      form.elements.lanes.value = 'left,right';
      form.querySelector('button[type="submit"]').disabled = true;
      clearButton.disabled = true;
      return;
    }
    const start = Math.max(0, rowAt(circle.x0 / canvas.clientWidth));
    const end = Math.min(windowData.rows_per_frame, rowAt(circle.x1 / canvas.clientWidth));
    form.elements.frame.value = sheetFrame;
    form.elements.start.value = start;
    form.elements.end.value = Math.max(start + 1, end);
    form.elements.lanes.value = circle.lanes[0] && circle.lanes[1] ? 'left,right' : circle.lanes[0] ? 'left' : 'right';
    form.querySelector('button[type="submit"]').disabled = false;
    clearButton.disabled = false;
  }

  async function openSheet(frame) {
    sheetFrame = frame;
    circle = undefined;
    image.hidden = true;
    imageStatus.hidden = false;
    imageStatus.textContent = '正在读取参考页…';
    syncForm();
    image.onload = () => {
      image.hidden = false;
      imageStatus.hidden = true;
      canvas.style.aspectRatio = `${image.naturalWidth} / ${image.naturalHeight}`;
      requestAnimationFrame(drawCircle);
    };
    image.onerror = () => {
      imageStatus.textContent = '该参考页缺少扫描材料，无法圈选，请送回实物复查。';
    };
    image.src = benchURL(windowData.reel, 'reference-sheet', { frame, profile: windowData.profile.profile });
    form.elements.frame.value = frame;
    references.querySelectorAll('button').forEach((button) => button.setAttribute('aria-pressed', String(Number(button.dataset.frame) === String(frame))));
  }

  async function open() {
    panel.hidden = false;
    result.replaceChildren();
    setStatus('正在定位实际参考页…');
    try {
      card = await request(benchURL(windowData.reel, 'reference', { profile: windowData.profile.profile }));
      const chips = card.patches.map((patch, index) => {
        const button = document.createElement('button');
        button.type = 'button';
        button.className = 'secondary reference-chip';
        button.dataset.frame = patch.frame;
        button.textContent = `${kindText[patch.kind]} · 第 ${patch.frame} 页 · 行 ${patch.rows.x0}–${patch.rows.x1 - 1}${patch.present ? '' : '（缺页）'}`;
        button.disabled = !patch.present;
        button.addEventListener('click', () => openSheet(patch.frame));
        return button;
      });
      references.replaceChildren(...chips);
      const firstPresent = card.patches.find((patch) => patch.present);
      if (firstPresent) await openSheet(firstPresent.frame);
      setStatus(card.usable ? '在参考页上按住拖动圈选可疑局部，松开后按圈选比较。' : `该标定现状不可用：${card.reason}`);
    } catch (error) {
      setStatus(error.message, true);
    }
  }

  canvas.addEventListener('pointerdown', (event) => {
    if (image.hidden) return;
    canvas.setPointerCapture(event.pointerId);
    dragging = { fraction: pointerFraction(event) };
  });
  canvas.addEventListener('pointermove', (event) => {
    if (!dragging) return;
    const width = canvas.clientWidth;
    const fractionNow = pointerFraction(event);
    const x = fractionNow * width;
    circle = {
      x0: Math.min(dragging.fraction, fractionNow) * width,
      x1: Math.max(dragging.fraction, fractionNow) * width,
      lanes: laneSetFromFraction(fractionNow),
    };
    drawCircle();
  });
  canvas.addEventListener('pointerup', () => {
    if (!dragging || !circle) return;
    dragging = undefined;
    if (circle.x1 - circle.x0 < 4) circle = undefined;
    drawCircle();
    syncForm();
  });
  new ResizeObserver(drawCircle).observe(canvas);

  clearButton.addEventListener('click', () => {
    circle = undefined;
    drawCircle();
    syncForm();
    result.replaceChildren();
  });

  form.addEventListener('submit', async (event) => {
    event.preventDefault();
    if (!windowData || !circle) return;
    const button = form.querySelector('button[type="submit"]');
    const controller = new AbortController();
    pending = controller;
    button.disabled = true;
    result.replaceChildren(paragraph('正在按现状与避开圈选重新计算端点和探针附近试听…'));
    auditionButton.disabled = true;
    try {
      const params = new URLSearchParams({
        ...windowData.params,
        probe_frame: probe.frame,
        probe_row: probe.row,
        exclusion_frame: form.elements.frame.value,
        exclusion_start: form.elements.start.value,
        exclusion_end: form.elements.end.value,
        exclusion_lanes: form.elements.lanes.value,
      });
      const data = await request(benchURL(windowData.reel, 'inspect', params), { signal: controller.signal });
      renderInspection(data);
      auditionButton.disabled = data.inspection.lanes.some((lane) => lane.status !== 'supported');
    } catch (error) {
      if (!controller.signal.aborted) result.replaceChildren(paragraph(error.message, true));
    } finally {
      if (pending === controller) button.disabled = false;
    }
  });

  function renderInspection(data) {
    const nodes = [];
    const selectedLanes = {
      0: form.elements.lanes.value.includes('left'),
      1: form.elements.lanes.value.includes('right'),
    };
    nodes.push(paragraph(`圈选触及 ${laneLabel(selectedLanes)} · 第 ${form.elements.frame.value} 页行 ${form.elements.start.value}–${form.elements.end.value - 1}`));
    for (const lane of data.inspection.lanes) {
      const title = document.createElement('p');
      title.className = 'inspection-lane-title';
      title.textContent = `${lane.lane === 0 ? '左' : '右'}声槽 · ${verdictText[lane.status]}`;
      nodes.push(title);
      for (const entry of lane.entries) {
        const line = document.createElement('p');
        const adjusted = entry.adjusted_mean === null || entry.adjusted_mean === undefined
          ? '无剩余参考'
          : `${compactNumber(entry.adjusted_mean)}（Δ ${signed(entry.adjusted_mean - entry.mean)}，排除 ${entry.excluded_cells}/${entry.cells} 单元）`;
        line.textContent = `${kindText[entry.kind]}端点：现状 ${compactNumber(entry.mean)} → 避开 ${adjusted}`;
        if (entry.status !== 'supported') line.classList.add('inspection-warning');
        nodes.push(line);
      }
      if (lane.status === 'supported') {
        nodes.push(paragraph(`避开后对比度 ${compactNumber(lane.contrast_after)}，端点变化可由剩余参考解释。`));
      }
    }
    const probeAudit = data.probe_audition;
    if (probeAudit.compared_frames === 0) {
      nodes.push(paragraph('探针邻域没有可读声槽行，试听差异无法在此处验证。', true));
    } else {
      nodes.push(paragraph(`探针附近 ${probeAudit.compared_frames} 个可读位置：变化样本 ${probeAudit.changed_samples.map(compactNumber).join(' / ')}（左／右），峰值差 ${probeAudit.peak_delta.join(' / ')}，均方根差 ${probeAudit.rms_delta.map(compactNumber).join(' / ')}。`));
    }
    nodes.push(paragraph(`整窗共同可读 ${data.window_comparison.compared_frames} 位置：变化样本 ${data.window_comparison.changed_samples.map(compactNumber).join(' / ')}（左／右），峰值差 ${data.window_comparison.peak_delta.join(' / ')}。`));
    result.replaceChildren(...nodes);
  }

  auditionButton.addEventListener('click', () => {
    if (!windowData) return;
    const params = new URLSearchParams({
      ...windowData.params,
      exclusion_frame: form.elements.frame.value,
      exclusion_start: form.elements.start.value,
      exclusion_end: form.elements.end.value,
      exclusion_lanes: form.elements.lanes.value,
    });
    media.hidden = false;
    auditionStatus.textContent = '正在载入避开后的试听…';
    auditionButton.disabled = true;
    media.src = benchURL(windowData.reel, 'inspect-audition', params);
    media.load();
  });
  media.addEventListener('loadedmetadata', () => {
    auditionStatus.textContent = '与原试听使用同一画格时钟，可对照播放。';
    auditionButton.disabled = false;
  });
  media.addEventListener('error', () => {
    if (media.hidden) return;
    auditionStatus.textContent = '试听载入失败：剩余参考不足，请送回实物复查。';
    auditionButton.disabled = false;
  });

  closeButton.addEventListener('click', () => {
    pending?.abort();
    panel.hidden = true;
    media.hidden = true;
    media.removeAttribute('src');
    media.load();
    image.removeAttribute('src');
    circle = undefined;
    result.replaceChildren();
    auditionStatus.textContent = '';
  });

  return {
    setWindow(data) {
      windowData = data;
      entry.disabled = false;
      probe = { frame: data.window.start, row: 0 };
      if (!panel.hidden) open();
    },
    select(frame, row) {
      probe = { frame, row };
    },
    start: () => entry.addEventListener('click', open),
  };
}

function paragraph(text, warning = false) {
  const node = document.createElement('p');
  node.textContent = text;
  if (warning) node.classList.add('inspection-warning');
  return node;
}

function signed(value) {
  const formatted = compactNumber(Math.abs(value));
  return value > 0 ? `+${formatted}` : value < 0 ? `-${formatted}` : '0';
}
