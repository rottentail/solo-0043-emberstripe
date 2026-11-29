import { absoluteAtTime, sampleOffset } from './coordinates.js';
import { captureURL } from './client.js';

// The audition display owns playback of the applied window. Its transport is
// expressed on the same picture clock as every other display: a target maps to
// a PCM sample offset, and playback time maps back to an absolute row.
export function audition(root, onTime) {
  const button = root.querySelector('#audition-button');
  const media = root.querySelector('#audition-media');
  const message = root.querySelector('#audition-status');
  let data, selected = 0;

  button.addEventListener('click', () => {
    if (!data) return;
    const src = captureURL(data.reel, 'audition', data.params);
    media.hidden = false;
    message.textContent = '正在载入当前区间…';
    button.disabled = true;
    media.src = src;
    media.load();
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
    onTime(absoluteAtTime(data, media.currentTime));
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
    },
    select(frame, row) {
      selected = sampleOffset(data, frame, row);
      if (!media.hidden && media.readyState >= 1) media.currentTime = selected / data.rate;
    },
  };
}
