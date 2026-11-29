import { captureURL, compactNumber, position, request } from './client.js';

const audibleKind = { sound: '声音一致', silence: '共同静音' };
const basisName = { position: '确认原扫描位置与读数', reading: '确认原读数（供声页无冻结摘要或已更换）' };
const weakReason = {
  different_sound: '当前材料重放与冻结声不同',
  new_material: '冻结时缺页，现已补到供声材料',
  now_silent: '冻结时有声，当前材料缺失',
  rail_match: '双方贴轨相符，原读数不可确认',
  silence_match: '双方共同静音，无读数可确认',
};
const pictureState = {
  replaced: '画面页已更换',
  added: '冻结后补到画面页',
  removed: '画面页现缺',
  unrecorded: '供声页在冻结窗外，无摘要可核对',
};

export function handoff(root) {
  const release = root.querySelector('#release-button');
  const verify = root.querySelector('#verify-button');
  const download = root.querySelector('#parcel-download');
  const scope = root.querySelector('#handoff-scope');
  const status = root.querySelector('#parcel-status');
  const recheckForm = root.querySelector('#recheck-form');
  const recheckScope = root.querySelector('#recheck-scope');
  const recheckResult = root.querySelector('#recheck-result');
  let current, receipt, busy = false;
  const address = (id) => `/parcels/${encodeURIComponent(id)}`;
  const stamp = ({ window, gauge }) => `${window.start}–${window.end - 1} 格 · ${gauge.profile}`;

  function overlap() {
    if (!receipt || !current) return null;
    const start = Math.max(receipt.index.window.start, current.window.start);
    const end = Math.min(receipt.index.window.end, current.window.end);
    return start < end ? { start, end } : null;
  }

  function syncRecheck() {
    recheckResult.replaceChildren();
    const common = overlap();
    recheckForm.hidden = !common;
    if (!common) return;
    const { start, end } = recheckForm.elements;
    start.min = end.min = common.start;
    start.max = end.max = common.end;
    start.value = common.start;
    end.value = common.end;
    recheckScope.textContent = `旧包 ${receipt.index.window.start}–${receipt.index.window.end - 1} 格与现窗共同覆盖 ${common.start}–${common.end - 1} 格，按现窗标定 ${current.profile.profile} 重放。`;
  }

  function runList(title, runs, rowsPerFrame, label) {
    const section = document.createElement('section');
    section.className = 'recheck-section';
    const heading = document.createElement('h3');
    heading.textContent = title;
    section.append(heading);
    if (!runs.length) {
      const empty = document.createElement('p');
      empty.className = 'muted';
      empty.textContent = '无';
      section.append(empty);
      return section;
    }
    const list = document.createElement('ul');
    for (const run of runs) {
      const item = document.createElement('li');
      item.textContent = `${label(run)} · ${position(run.row_start, rowsPerFrame)}起 · ${compactNumber(run.row_end - run.row_start)} 行`;
      list.append(item);
    }
    section.append(list);
    return section;
  }

  function renderRecheck(report) {
    const rowsPerFrame = report.rows_per_frame;
    const { totals } = report;
    const summary = document.createElement('p');
    summary.className = 'recheck-summary';
    const drift = [
      report.reel_same ? '卷摘要一致' : '卷已变化',
      report.gauge_same ? '标定端点未变' : '标定端点已漂移',
      report.frozen_profile === report.profile ? `标定 ${report.profile}` : `冻结标定 ${report.frozen_profile}，现按 ${report.profile} 重放`,
    ];
    summary.textContent = `核对 ${report.segment.start}–${report.segment.end - 1} 格 · ${drift.join(' · ')}`;
    const count = document.createElement('p');
    count.className = 'recheck-summary';
    count.textContent = `共同覆盖 ${compactNumber(totals.rows)} 行 · 一致 ${compactNumber(totals.audible_rows)} 行（含声音 ${compactNumber(totals.sound_rows)} 行）· 可确认 ${compactNumber(totals.confirmed_rows)} 行 · 证据弱 ${compactNumber(totals.weak_rows)} 行`;
    const sections = [
      runList('本次可复听到同样声音的范围', report.audible, rowsPerFrame, (run) => audibleKind[run.kind]),
      runList('能用当前材料确认原扫描位置或原读数的范围', report.confirmed, rowsPerFrame, (run) => basisName[run.basis]),
      runList('包完好但证据弱的位置', report.weak, rowsPerFrame, (run) => weakReason[run.reason]),
    ];
    if (report.pictures.length) {
      const list = document.createElement('ul');
      for (const page of report.pictures) {
        const item = document.createElement('li');
        item.textContent = `${page.frame} 格 · ${pictureState[page.state]}`;
        list.append(item);
      }
      const pages = document.createElement('section');
      pages.className = 'recheck-section';
      const heading = document.createElement('h3');
      heading.textContent = '扫描页变化';
      pages.append(heading, list);
      sections.push(pages);
    }
    const decision = document.createElement('p');
    decision.className = 'muted';
    decision.textContent = '证据弱的位置已列出，领班可据此决定继续用包、补证或重新冻结。';
    recheckResult.replaceChildren(summary, count, ...sections, decision);
  }

  release.addEventListener('click', async () => {
    if (!current || busy) return;
    const context = current;
    busy = release.disabled = true;
    verify.hidden = download.hidden = true;
    status.textContent = '正在冻结声轨与画格索引…';
    try {
      receipt = await request(captureURL(context.reel, 'release', context.params), { method: 'POST' });
      status.textContent = `已冻结 ${stamp(receipt.index)} · ${receipt.id}`;
      download.href = address(receipt.id);
      download.download = `${receipt.id}.zip`;
      verify.hidden = download.hidden = false;
    } catch (error) {
      receipt = undefined;
      status.textContent = `冻结失败。${error.message}`;
    } finally {
      busy = release.disabled = false;
      syncRecheck();
    }
  });

  verify.addEventListener('click', async () => {
    if (!receipt || busy) return;
    const frozen = receipt;
    busy = release.disabled = verify.disabled = true;
    status.textContent = '正在核验包摘要、索引和声轨…';
    try {
      const checked = await request(`${address(frozen.id)}/verify`);
      if (checked.id !== frozen.id) throw new Error('交接包标识与冻结结果不一致。');
      status.textContent = `校验通过 · ${stamp(checked.index)} · ${compactNumber(checked.wave.sample_frames)} 个双声道采样帧`;
    } catch (error) {
      status.textContent = `校验失败。${error.message}`;
    } finally {
      busy = release.disabled = verify.disabled = false;
    }
  });

  recheckForm.addEventListener('submit', async (event) => {
    event.preventDefault();
    if (!receipt || !current || busy) return;
    const frozen = receipt;
    const profile = current.profile.profile;
    const { start, end } = recheckForm.elements;
    busy = release.disabled = verify.disabled = true;
    recheckResult.textContent = '正在用当前材料重放冻结段…';
    try {
      const params = new URLSearchParams({ start: start.value, end: end.value, profile });
      const report = await request(`${address(frozen.id)}/recheck?${params}`);
      if (report.parcel !== frozen.id) throw new Error('重现核对返回了其他交接包。');
      renderRecheck(report);
    } catch (error) {
      recheckResult.textContent = `重现核对失败。${error.message}`;
    } finally {
      busy = release.disabled = verify.disabled = false;
    }
  });

  return {
    setWindow(data) {
      current = data;
      scope.textContent = `将冻结 ${data.window.start}–${data.window.end - 1} 格 · 标定 ${data.profile.profile}`;
      release.disabled = busy;
      syncRecheck();
    },
  };
}
