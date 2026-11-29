import { captureURL } from './client.js';

const routeNames = Object.freeze({ stereo: '立体声（左右原槽）', left: '只听左槽（原左声槽样本，双耳同听）', right: '只听右槽（原右声槽样本，双耳同听）' });
const laneByRoute = Object.freeze({ left: 0, right: 1 });

export function audition(root, onTime, onRoute) {
  const button = root.querySelector('#audition-button');
  const media = root.querySelector('#audition-media');
  const message = root.querySelector('#audition-status');
  const routeNote = root.querySelector('#audition-route');
  const routeButtons = [...root.querySelectorAll('[data-route]')];
  let data, selected = 0;
  let route = 'stereo';
  let audioCtx, sourceNode, splitter, merger, routeError = false;

  function ensureGraph() {
    if (audioCtx || routeError) return !routeError;
    const Ctor = window.AudioContext || window.webkitAudioContext;
    if (!Ctor) {
      routeError = true;
      routeButtons.forEach((item) => { item.disabled = item.dataset.route !== 'stereo'; });
      message.textContent = '当前浏览器不支持声道路由，仅可立体声试听。';
      return false;
    }
    try {
      audioCtx = new Ctor();
      sourceNode = audioCtx.createMediaElementSource(media);
      splitter = audioCtx.createChannelSplitter(2);
      merger = audioCtx.createChannelMerger(2);
      sourceNode.connect(splitter);
    } catch (error) {
      routeError = true;
      routeButtons.forEach((item) => { item.disabled = item.dataset.route !== 'stereo'; });
      message.textContent = '声道路由初始化失败，仅可立体声试听。';
      return false;
    }
    return true;
  }

  function applyRoute(next) {
    if (!audioCtx) return;
    // Tear down every route from the previous mode before rewiring.
    sourceNode.disconnect();
    splitter.disconnect();
    merger.disconnect();
    sourceNode.connect(splitter);
    if (next === 'stereo') {
      // Keep the original two-channel image untouched for the default route.
      sourceNode.connect(audioCtx.destination);
      return;
    }
    const lane = laneByRoute[next];
    // Feed the selected original lane into both ear cups so a single-side
    // check stays audible without panning the other slot into the signal.
    splitter.connect(merger, lane, 0);
    splitter.connect(merger, lane, 1);
    merger.connect(audioCtx.destination);
  }

  function announceRoute() {
    routeButtons.forEach((item) => item.setAttribute('aria-pressed', String(item.dataset.route === route)));
    onRoute?.(route);
    if (media.hidden) {
      routeNote.hidden = true;
      return;
    }
    if (route === 'stereo') {
      routeNote.hidden = true;
    } else {
      routeNote.hidden = false;
      routeNote.textContent = `${routeNames[route]} · 静音只表示该槽本身安静；声槽缺页与卷外缺口请看波形底色和覆盖区间。`;
    }
  }

  routeButtons.forEach((item) => {
    item.addEventListener('click', () => {
      const next = item.dataset.route;
      if (next === route || item.disabled) return;
      // Routing only rewires the live graph: currentTime and the loaded WAV
      // are preserved, so the position under review keeps playing.
      if (next !== 'stereo' && !ensureGraph()) return;
      if (audioCtx?.state === 'suspended') audioCtx.resume();
      route = next;
      applyRoute(route);
      announceRoute();
    });
  });

  button.addEventListener('click', () => {
    if (!data) return;
    const src = captureURL(data.reel, 'audition', data.params);
    media.hidden = false;
    message.textContent = '正在载入当前区间…';
    button.disabled = true;
    media.src = src;
    media.load();
    announceRoute();
  });
  media.addEventListener('loadedmetadata', () => {
    media.currentTime = selected / data.rate;
    message.textContent = '可播放或拖动定位';
  });
  media.addEventListener('error', () => {
    if (media.hidden) return;
    message.textContent = '试听载入失败，请重试。';
    button.disabled = false;
  });
  media.addEventListener('timeupdate', () => {
    if (media.hidden || !data) return;
    onTime(data.window.start * data.rows_per_frame + Math.round(media.currentTime * data.rate));
  });

  return {
    setWindow(windowData) {
      data = windowData;
      selected = 0;
      media.hidden = true;
      media.removeAttribute('src');
      media.load();
      button.disabled = false;
      message.textContent = '';
      routeNote.hidden = true;
    },
    select(frame, row) {
      selected = (frame - data.window.start) * data.rows_per_frame + row;
      if (!media.hidden && media.readyState >= 1) media.currentTime = selected / data.rate;
    },
  };
}
