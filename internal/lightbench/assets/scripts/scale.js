// The energy scale is shared across the waveform, its axis labels and the
// audit trail. "auto" follows the readable material of the current window;
// a locked scale is a frozen level the operator can revisit and compare
// adjacent windows against. Zero fill never contributes to either.

const storageKey = 'emberstripe.scale.v1';

export function energyScale(root, onChange) {
  const note = root.querySelector('#scale-note');
  const status = root.querySelector('#scale-status');
  const state = root.querySelector('#scale-state');
  const lock = root.querySelector('#scale-lock');
  const unlock = root.querySelector('#scale-unlock');
  const input = root.querySelector('#scale-value');
  const recall = root.querySelector('#scale-recall');
  let data;      // current window readout
  let locked;    // { level, reel, profile, window, source, lanes?, pinned? }
  let notice;    // cross-reel applicability text, if any

  function load() {
    try {
      const saved = JSON.parse(localStorage.getItem(storageKey) ?? 'null');
      if (saved && Number.isFinite(saved.level) && saved.level > 0) locked = saved;
    } catch { locked = undefined; }
  }
  function save() {
    try {
      if (locked) localStorage.setItem(storageKey, JSON.stringify(locked));
      else localStorage.removeItem(storageKey);
    } catch { /* storage may be unavailable; the session still holds the lock */ }
  }

  function sameCalibration(profile) {
    const mine = locked.lanes;
    const theirs = data.calibrations?.[profile]?.lanes;
    if (!mine || !theirs) return false;
    return mine.every((lane, index) => {
      const other = theirs[index];
      return other && Math.abs(lane.dark - other.dark) < 0.5 && Math.abs(lane.clear - other.clear) < 0.5;
    });
  }

  // applicability explains whether a locked scale measured on another reel
  // (or earlier point) still describes this window's amplitude.
  function applicability() {
    if (!locked) return undefined;
    if (locked.reel !== data.reel) {
      if (locked.profile !== data.profile.profile) {
        return { warn: true, text: `刻度取自 ${locked.reel} 的标定 ${locked.profile}，当前卷使用 ${data.profile.profile}，端点不同，读数不可直接比较。` };
      }
      if (!sameCalibration(locked.profile)) {
        return { warn: true, text: `刻度取自 ${locked.reel}；当前卷的标定 ${locked.profile} 暗亮端点不同，同一刻度不能直接沿用。` };
      }
      return { warn: false, text: `刻度取自 ${locked.reel}；当前卷的标定 ${locked.profile} 端点一致，可继续沿用。` };
    }
    if (locked.profile !== data.profile.profile) {
      return { warn: true, text: `刻度取自标定 ${locked.profile}，当前为 ${data.profile.profile}；不同标定下的幅度不可直接比较。` };
    }
    return undefined;
  }

  function level() {
    if (locked) return locked.level;
    return data?.scale?.auto || 0;
  }

  function render() {
    if (!data) return;
    const active = level();
    const auto = data.scale?.auto || 0;
    onChange(active);
    state.textContent = locked
      ? `已锁定 ${active.toLocaleString('zh-CN')}`
      : auto
        ? `随窗自适应 ${auto.toLocaleString('zh-CN')}`
        : '无可读幅度';
    status.textContent = locked
      ? `锁定刻度 · ${locked.source}`
      : `自动刻度只取可读行，补零 ${data.scale.zero_fill_rows.toLocaleString('zh-CN')} 行不参与`;
    input.value = active || '';
    lock.disabled = Boolean(locked) || !auto;
    unlock.disabled = !locked;
    recall.hidden = !locked;
    const message = applicability();
    notice = message;
    note.textContent = message?.text ?? '';
    note.toggleAttribute('data-warn', Boolean(message?.warn));
    note.toggleAttribute('data-same', Boolean(message && !message.warn));
  }

  lock?.addEventListener('click', () => {
    if (!data) return;
    const auto = data.scale?.auto;
    if (!auto) return;
    locked = {
      level: input.valueAsNumber > 0 ? Math.min(32767, Math.round(input.valueAsNumber)) : auto,
      reel: data.reel,
      profile: data.profile.profile,
      window: { ...data.window },
      source: `${data.reel} · ${data.profile.profile} · ${data.window.start}–${data.window.end - 1} 格`,
      lanes: data.calibrations?.[data.profile.profile]?.lanes,
    };
    save();
    render();
  });

  unlock?.addEventListener('click', () => {
    locked = undefined;
    save();
    render();
  });

  // Editing the field while locked re-pins the level (e.g. tightening a short
  // window's view) while keeping the reel and calibration provenance.
  input?.addEventListener('change', () => {
    if (!locked) return;
    const value = input.valueAsNumber;
    if (Number.isFinite(value) && value > 0) {
      locked.level = Math.min(32767, Math.round(value));
      save();
      render();
    } else {
      render();
    }
  });

  recall?.addEventListener('click', () => {
    if (!locked) return;
    const start = locked.window?.start ?? 0;
    const end = locked.window?.end ?? start + 1;
    const params = new URLSearchParams({ start, end, profile: locked.profile });
    location.assign(`/lightbench/${encodeURIComponent(locked.reel)}?${params}`);
  });

  load();

  return {
    setWindow(windowData) {
      data = windowData;
      render();
    },
    // The level the waveform should draw against right now.
    level,
    // What the locked scale means on the current reel/window; "" when there
    // is no lock or it applies unchanged.
    applicability,
    locked: () => locked,
  };
}

