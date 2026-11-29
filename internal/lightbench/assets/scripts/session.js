import { benchURL, request } from './client.js';
import { ruler } from './ruler.js';
import { previewPanel } from './preview.js';

export function windowController(root, onWindow) {
  const reel = root.dataset.reel;
  const form = root.querySelector('#window-form');
  const message = root.querySelector('#window-status');
  const submit = form.querySelector('button');
  let current;
  let previewSeq = 0;
  let previewTimer = 0;
  let previewController;

  const rail = ruler(root, (candidate, settled) => panel.candidateChanged(candidate, settled));
  const panel = previewPanel(root, rail, {
    requestPreview: (candidate) => schedulePreview(candidate),
    apply: applyCandidate,
    applied: (data) => onWindow(data),
  });

  async function loadHeader() {
    const header = await request(`/captures/${encodeURIComponent(reel)}/header`);
    rail.configure(header.frames);
  }

  function profile() {
    return Object.fromEntries(new FormData(form)).profile;
  }

  // Continuous drags only schedule a cheap coverage preview. Each scheduling
  // claims the next monotonic sequence immediately (even while debounced), so a
  // newer drag invalidates any request still waiting behind the timer. Any
  // response arriving after a newer drag or after the candidate returned to an
  // earlier spot is dropped.
  function schedulePreview(candidate) {
    clearTimeout(previewTimer);
    const seq = ++previewSeq;
    previewTimer = setTimeout(() => { void fetchPreview(candidate, seq); }, 120);
  }

  async function fetchPreview(candidate, seq) {
    previewController?.abort();
    const controller = new AbortController();
    previewController = controller;
    const params = new URLSearchParams({
      start: String(candidate.start),
      end: String(candidate.end),
      profile: profile(),
      base_start: String(current.window.start),
      base_end: String(current.window.end),
    });
    try {
      const data = await request(benchURL(reel, 'preview', params), { signal: controller.signal });
      if (seq !== previewSeq) return;
      if (!panel.acceptPreview(data)) return;
      rail.setCandidate(candidate, data);
    } catch (error) {
      if (seq !== previewSeq || controller.signal.aborted) return;
      panel.previewFailed(error.message);
    }
  }

  // Applying always goes through the full window endpoint, which recomputes the
  // PCM-backed readout. The panel cross-checks the returned coverage against the
  // last accepted preview before the new window replaces the audition state.
  async function applyCandidate(candidate) {
    const params = { start: String(candidate.start), end: String(candidate.end), profile: profile() };
    const data = await request(benchURL(reel, 'window', params));
    current = { ...data, reel, params };
    form.elements.start.value = candidate.start;
    form.elements.end.value = candidate.end;
    return data;
  }

  async function update(event) {
    event?.preventDefault();
    if (submit.disabled) return;
    const params = Object.fromEntries(new FormData(form));
    submit.disabled = true;
    delete message.dataset.error;
    message.textContent = '正在读取声槽与扫描页…';
    try {
      const data = await request(benchURL(reel, 'window', params));
      current = { ...data, reel, params };
      message.textContent = `当前窗口 ${data.window.start}–${data.window.end - 1} 格 · 标定 ${data.profile.profile}`;
      panel.setApplied(data);
      onWindow(current);
    } catch (error) {
      const previous = current ? ` 仍在查看 ${current.window.start}–${current.window.end - 1} 格，标定 ${current.profile.profile}。` : '';
      message.dataset.error = '';
      message.textContent = error.message + previous;
    } finally {
      submit.disabled = false;
    }
  }

  form.addEventListener('submit', update);
  return {
    async start() {
      await loadHeader();
      return update();
    },
  };
}
