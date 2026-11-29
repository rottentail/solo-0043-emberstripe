import { compactNumber } from './client.js';

const soundLabels = {
  readable: '声槽可读',
  missing_sheet: '声槽缺页',
  outside_capture: '移出卷界',
  mixed: '卷尾边界混合',
};

const keyOf = (window) => `${window.start}:${window.end}`;
const rangeText = (window) => `第 ${window.start}–${window.end - 1} 格`;

// previewPanel owns the change-revision bookkeeping. Every candidate change
// away from the applied window mints a local serial. A server response is only
// accepted when it still matches the candidate that produced it, so a stale
// preview can never label the wrong change.
export function previewPanel(root, rail, callbacks) {
  const revision = root.querySelector('#preview-revision');
  const summary = root.querySelector('#preview-summary');
  const list = root.querySelector('#preview-segments');
  const applyButton = root.querySelector('#preview-apply');
  const retryButton = root.querySelector('#preview-retry');
  const resetButton = root.querySelector('#preview-reset');
  const status = root.querySelector('#preview-status');

  let applied = null;
  let candidate = null;
  let changeSerial = 0;
  let previewKey = null;
  let previewData = null;
  let previewFailedFlag = false;
  let applying = false;

  function segmentLine(segment, kind) {
    const span = segment.end - segment.start === 1
      ? `第 ${segment.start} 格`
      : `第 ${segment.start}–${segment.end - 1} 格`;
    const tags = [];
    if (segment.picture_gap && segment.readable_rows > 0) tags.push('有声无画');
    if (!segment.picture_gap && segment.readable_rows === 0) tags.push('有画无声');
    if (segment.picture_gap && segment.readable_rows === 0) tags.push('画声俱缺');
    tags.push(soundLabels[segment.sound_status] ?? segment.sound_status);
    return `${kind === 'added' ? '纳入' : '移出'} ${span} · ${tags.join(' · ')} · ${compactNumber(segment.readable_rows)} 行可听`;
  }

  function markError(message) {
    delete status.dataset.ok;
    status.dataset.error = '';
    status.textContent = message;
  }
  function markInfo(message) {
    delete status.dataset.error;
    status.dataset.ok = '';
    status.textContent = message;
  }

  function render() {
    if (!applied || !candidate) return;
    const same = keyOf(applied) === keyOf(candidate);
    resetButton.hidden = same;
    applyButton.disabled = same || applying;
    retryButton.hidden = same || applying || !previewFailedFlag || previewKey === keyOf(candidate);
    applyButton.textContent = same ? '应用此次改动' : `应用改动 #${changeSerial}`;
    if (same) {
      revision.textContent = `已应用窗 · ${rangeText(applied)}`;
      summary.textContent = '候选窗与已应用试听窗一致，拖动两端或整体移动可查看差异。';
      list.replaceChildren();
      return;
    }
    revision.textContent = `改动 #${changeSerial} · ${rangeText(applied)} → ${rangeText(candidate)}`;
    if (previewKey !== keyOf(candidate)) {
      summary.textContent = '正在生成轻量预览（只读覆盖，不重算声轨）…';
      list.replaceChildren();
      return;
    }
    const diff = previewData.diff;
    summary.textContent = `可听行变化：新增 ${compactNumber(diff.added_readable_rows)} 行，丢掉 ${compactNumber(diff.lost_readable_rows)} 行。`;
    const entries = [
      ...diff.added_segments.map((segment) => ({ segment, kind: 'added' })),
      ...diff.removed_segments.map((segment) => ({ segment, kind: 'removed' })),
    ];
    list.replaceChildren(...entries.map(({ segment, kind }) => {
      const item = document.createElement('li');
      item.className = `segment segment-${kind}`;
      item.textContent = segmentLine(segment, kind);
      return item;
    }));
  }

  // Coverage runs compare on the same picture-row clock and the same immutable
  // reel snapshot, so the previewed diff and the applied window can be rechecked
  // against one set of missing pages and reel-tail boundaries.
  function sameCoverage(left, right) {
    return JSON.stringify(left) === JSON.stringify(right);
  }

  applyButton.addEventListener('click', async () => {
    if (!applied || !candidate || applying || keyOf(applied) === keyOf(candidate)) return;
    const serial = changeSerial;
    const target = { ...candidate };
    const hadPreview = previewKey === keyOf(target) && previewData;
    applying = true;
    applyButton.disabled = true;
    markInfo(`正在应用改动 #${serial} …`);
    try {
      const data = await callbacks.apply(target);
      if (hadPreview) {
        if (data.source_sha256 !== previewData.source_sha256) {
          throw new Error('卷快照与预览时不一致，');
        }
        if (!sameCoverage(data.coverage, previewData.coverage)) {
          throw new Error('应用后覆盖区间与预览差异对不上，');
        }
      }
      applied = { start: data.window.start, end: data.window.end };
      candidate = { ...applied };
      previewKey = null;
      previewData = null;
      rail.setApplied(applied);
      callbacks.applied(data);
      const check = hadPreview
        ? '已通过同批缺页与卷尾边界复核'
        : '预览尚未返回，未做差异复核；可拖动后再次预览核对';
      markInfo(`改动 #${serial} 已应用并${check}，覆盖 ${compactNumber(data.coverage.length)} 段。`);
    } catch (error) {
      candidate = { ...applied };
      changeSerial = 0;
      rail.reset();
      previewKey = null;
      previewData = null;
      previewFailedFlag = false;
      markError(`改动 #${serial} 应用失败：${error.message}已保留原试听窗 ${rangeText(applied)}，可继续试听或重试。`);
    } finally {
      applying = false;
      render();
    }
  });

  resetButton.addEventListener('click', () => {
    candidate = { ...applied };
    changeSerial = 0;
    previewKey = null;
    previewData = null;
    previewFailedFlag = false;
    rail.reset();
    markInfo(`已回到原试听窗 ${rangeText(applied)}。`);
    render();
  });

  retryButton.addEventListener('click', () => {
    if (!candidate || keyOf(candidate) === keyOf(applied)) return;
    previewFailedFlag = false;
    markInfo(`正在重试改动 #${changeSerial} 的预览…`);
    render();
    callbacks.requestPreview({ ...candidate }, changeSerial);
  });

  return {
    setApplied(data) {
      applied = { start: data.window.start, end: data.window.end };
      candidate = { ...applied };
      changeSerial = 0;
      previewKey = null;
      previewData = null;
      previewFailedFlag = false;
      status.textContent = '';
      rail.setApplied(applied);
      render();
    },
    // Called on every local drag movement and on release. A new serial is only
    // minted when the candidate actually changes away from the applied window,
    // so dragging back to an earlier spot still counts as a new change attempt.
    candidateChanged(window, settled) {
      const previous = candidate;
      candidate = { ...window };
      if (previous && keyOf(previous) !== keyOf(candidate) && keyOf(candidate) !== keyOf(applied)) {
        changeSerial += 1;
      }
      if (previewKey !== keyOf(candidate)) {
        previewKey = null;
        previewData = null;
        previewFailedFlag = false;
      }
      render();
      if (settled && keyOf(candidate) !== keyOf(applied)) {
        callbacks.requestPreview({ ...candidate }, changeSerial);
      }
    },
    acceptPreview(data) {
      if (!candidate || keyOf(data.candidate) !== keyOf(candidate) || keyOf(candidate) === keyOf(applied)) {
        return false;
      }
      previewKey = keyOf(candidate);
      previewData = data;
      previewFailedFlag = false;
      markInfo(`改动 #${changeSerial} 预览已返回 · 覆盖 ${compactNumber(data.coverage.length)} 段 · 卷快照 ${data.source_sha256.slice(0, 12)}…`);
      render();
      return true;
    },
    previewFailed(message) {
      if (candidate && keyOf(candidate) !== keyOf(applied)) {
        previewFailedFlag = true;
        markError(`改动 #${changeSerial} 预览失败：${message} 可重试、继续拖动或直接应用。`);
        render();
      }
    },
  };
}
