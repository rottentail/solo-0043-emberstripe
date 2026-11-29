import { captureURL, request } from './client.js';

// On the 8–1024 px wide exports the discussion group actually receives, many
// picture rows land on one display pixel. This panel keeps the chosen local
// range, both probe addresses and a second export size, and shows which
// positions the currently loaded catalog can reproduce.
export function diagnosis(root) {
  const form = root.querySelector('#diagnosis-form');
  const preview = root.querySelector('#diagnosis-preview');
  const altPreview = root.querySelector('#diagnosis-alt-preview');
  const status = root.querySelector('#diagnosis-status');
  const detail = root.querySelector('#diagnosis-detail');
  const link = root.querySelector('#diagnosis-open');
  const altLink = root.querySelector('#diagnosis-alt-open');
  const verify = root.querySelector('#diagnosis-check');
  let current, busy = false, smallParams;

  function readParams() {
    const values = Object.fromEntries(new FormData(form));
    const params = {
      frame: values.frame,
      profile: current.profile.profile,
      row_start: values.row_start,
      row_end: values.row_end,
      probe1: values.probe1,
      probe2: values.probe2,
    };
    const start = Number(params.row_start), end = Number(params.row_end);
    const low = Number(params.probe1), high = Number(params.probe2);
    if (!(start < end)) throw new Error('起始行需小于截止行。');
    if (low < start || low >= end || high < start || high >= end) {
      throw new Error('两个探针需落在所选局部范围内。');
    }
    return params;
  }

  function open(image, linkNode, params, width, height) {
    const sized = { ...params, width: String(width), height: String(height) };
    image.src = captureURL(current.reel, 'overlay', sized);
    linkNode.href = image.src;
    linkNode.download = `诊断-${current.reel}-${params.frame}-${params.row_start}-${params.row_end}-${width}x${height}.png`;
    linkNode.hidden = false;
    image.hidden = false;
    return sized;
  }
  form.addEventListener('input', (event) => {
    if (event.target === form.elements.row_start) form.elements.row_start.dataset.edited = '1';
  });

  form.addEventListener('submit', (event) => {
    event.preventDefault();
    if (!current || busy) return;
    let base;
    try {
      base = readParams();
    } catch (error) {
      status.textContent = error.message;
      return;
    }
    smallParams = open(preview, link, base, form.elements.width.value, form.elements.height.value);
    open(altPreview, altLink, base, form.elements.alt_width.value, form.elements.alt_height.value);
    detail.replaceChildren();
    verify.hidden = false;
    status.textContent = '已按两种导出尺寸打开同一局部，可分别下载或复核。';
  });

  verify.addEventListener('click', async () => {
    if (!current || busy || !smallParams) return;
    busy = true;
    verify.disabled = true;
    status.textContent = '正在核对随图证据与当前扫描材料…';
    try {
      const image = await fetch(preview.src);
      const verdict = await request(captureURL(current.reel, 'overlay/check', {}), {
        method: 'POST',
        headers: { 'Content-Type': 'image/png' },
        body: await image.blob(),
      });
      const lines = [
        `卷快照 ${verdict.capture.match ? '一致' : '已被同名补扫替换'}`,
        `可复现 ${verdict.summary.reproducible} · 部分 ${verdict.summary.partial} · 仅标注 ${verdict.summary.annotation_only} · 已补扫 ${verdict.summary.rescanned} · 待重扫 ${verdict.summary.pending_rescan}`,
      ];
      if (verdict.pixel_collision) {
        const read = verdict.pixel_collision.reads.map((item) => `${item.id} 行 ${item.row}`).join(' / ');
        lines.push(`两探针落在同一显示像素 ${verdict.pixel_collision.pixel_y}，读址仍独立：${read}`);
      }
      for (const probe of verdict.probes) {
        const sound = probe.sound ? ` · 声音 ${probe.sound.status}` : '';
        lines.push(`${probe.id} 行 ${probe.row} · ${probe.status} · 画面 ${probe.picture.status}${sound}`);
      }
      detail.replaceChildren(...lines.map((line) => {
        const item = document.createElement('li');
        item.textContent = line;
        return item;
      }));
      status.textContent = '复核完成。';
    } catch (error) {
      status.textContent = error.message;
    } finally {
      busy = false;
      verify.disabled = false;
    }
  });

  return {
    setWindow(data) {
      current = data;
      form.elements.frame.min = data.window.start;
      form.elements.frame.max = data.window.end - 1;
      form.elements.frame.value = data.window.start;
      form.elements.row_start.min = 0;
      form.elements.row_start.max = data.rows_per_frame - 1;
      form.elements.row_end.min = 1;
      form.elements.row_end.max = data.rows_per_frame;
      form.elements.row_start.value = 0;
      form.elements.row_end.value = data.rows_per_frame;
      form.elements.probe1.max = data.rows_per_frame - 1;
      form.elements.probe2.max = data.rows_per_frame - 1;
      form.elements.probe1.value = 0;
      form.elements.probe2.value = Math.min(data.rows_per_frame - 1, 1);
      smallParams = undefined;
      preview.hidden = altPreview.hidden = true;
      link.hidden = altLink.hidden = true;
      verify.hidden = true;
      detail.replaceChildren();
      delete form.elements.row_start.dataset.edited;
      status.textContent = `当前窗口 ${data.window.start}–${data.window.end - 1} 格，可圈选局部范围与两个探针。`;
    },
    // A click on the strip or waveform fills whichever probe is armed and, until
    // the operator edits it, the start of the local range.
    select(frame, row) {
      if (!current) return;
      form.elements.frame.value = frame;
      const armed = form.querySelector('input[name="arm"]:checked')?.value === 'p2' ? 'probe2' : 'probe1';
      form.elements[armed].value = row;
      const start = Number(form.elements.row_start.value);
      if (!form.elements.row_start.dataset.edited && start > row) {
        form.elements.row_start.value = row;
      }
    },
  };
}
