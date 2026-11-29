import { captureURL, compactNumber, request } from './client.js';

export function handoff(root) {
  const release = root.querySelector('#release-button');
  const verify = root.querySelector('#verify-button');
  const download = root.querySelector('#parcel-download');
  const scope = root.querySelector('#handoff-scope');
  const status = root.querySelector('#parcel-status');
  const identityBox = root.querySelector('#parcel-identity');
  const identity = {
    media: root.querySelector('#identity-media'),
    encoding: root.querySelector('#identity-encoding'),
    content: root.querySelector('#identity-content'),
    frames: root.querySelector('#identity-frames'),
  };
  let current, receipt, busy = false;
  const address = (id) => `/parcels/${encodeURIComponent(id)}`;
  const stamp = ({ window, gauge }) => `${window.start}–${window.end - 1} 格 · ${gauge.profile}`;
  const short = (digest) => `${digest.slice(0, 12)}…`;
  const media = (index) => index.media ?? 'sound.wav';
  const format = (data) => data.media ? `FLAC · ${data.media.bits_per_sample} 位 ${data.media.rate} 赫兹` : `WAV · ${data.wave.bits ?? 16} 位 ${data.wave.rate} 赫兹`;

  function describe(data) {
    identityBox.hidden = false;
    identity.media.textContent = media(data.index);
    identity.encoding.textContent = short(data.audio.encoding_sha256);
    identity.encoding.title = data.audio.encoding_sha256;
    identity.content.textContent = short(data.audio.content_sha256);
    identity.content.title = data.audio.content_sha256;
    identity.frames.textContent = data.media
      ? `${compactNumber(data.media.sample_frames)} 个采样帧 · ${compactNumber(data.index.media_frames.length)} 个媒体帧 / ${compactNumber(data.index.content_frames?.length ?? 0)} 个画格帧`
      : `${compactNumber(data.audio.sample_frames)} 个采样帧 · 旧版 WAV 包`;
  }

  release.addEventListener('click', async () => {
    if (!current || busy) return;
    const context = current;
    busy = release.disabled = true;
    verify.hidden = download.hidden = true;
    identityBox.hidden = true;
    status.textContent = '正在冻结 FLAC 声轨与画格索引…';
    try {
      receipt = await request(captureURL(context.reel, 'release', context.params), { method: 'POST' });
      status.textContent = `已冻结 ${stamp(receipt.index)} · ${format(receipt)} · ${compactNumber(receipt.bytes)} 字节`;
      download.href = address(receipt.id);
      download.download = `${receipt.id}.zip`;
      verify.hidden = download.hidden = false;
      describe(receipt);
    } catch (error) {
      receipt = undefined;
      status.textContent = `冻结失败。${error.message}`;
    } finally {
      busy = release.disabled = false;
    }
  });

  verify.addEventListener('click', async () => {
    if (!receipt || busy) return;
    const frozen = receipt;
    busy = release.disabled = verify.disabled = true;
    status.textContent = '正在核验包摘要、编码身份、内容身份与逐帧索引…';
    try {
      const checked = await request(`${address(frozen.id)}/verify`);
      if (checked.id !== frozen.id) throw new Error('交接包标识与冻结结果不一致。');
      if (checked.audio.content_sha256 !== frozen.audio.content_sha256) throw new Error('解码内容身份与冻结结果不一致。');
      const checks = checked.checks.map((check) => check.name).join(' / ');
      status.textContent = `校验通过（${checks}）· ${stamp(checked.index)} · ${format(checked)} · ${compactNumber(checked.audio.sample_frames)} 个双声道采样帧`;
      describe(checked);
    } catch (error) {
      status.textContent = `校验失败。${error.message}`;
    } finally {
      busy = release.disabled = verify.disabled = false;
    }
  });

  return {
    setWindow(data) {
      current = data;
      scope.textContent = `将冻结 ${data.window.start}–${data.window.end - 1} 格 · 标定 ${data.profile.profile}`;
      release.disabled = busy;
    },
  };
}
