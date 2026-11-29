// Ruler renders the whole reel as a frame grid with a draggable audition
// window bracket. Drags update the candidate locally and immediately; network
// previews are scheduled separately by the session controller.
export function ruler(root, onCandidate) {
  const rail = root.querySelector('#ruler');
  const track = root.querySelector('#ruler-track');
  const bracket = root.querySelector('#ruler-candidate');
  let reelFrames = 0;
  let applied = { start: 0, end: 0 };
  let candidate = { start: 0, end: 0 };
  let preview = null;

  const pct = (frame) => `${(frame / reelFrames) * 100}%`;

  function render() {
    if (!reelFrames) return;
    rail.hidden = false;
    const gapFrames = new Set((preview?.frames ?? []).filter((frame) => frame.depth === 0).map((frame) => frame.frame));
    track.replaceChildren(...Array.from({ length: reelFrames }, (_, frame) => {
      const cell = document.createElement('span');
      cell.className = 'ruler-cell';
      cell.dataset.frame = String(frame);
      const inCandidate = frame >= candidate.start && frame < candidate.end;
      const inApplied = frame >= applied.start && frame < applied.end;
      if (inCandidate) cell.classList.add('in-candidate');
      if (inApplied) cell.classList.add('in-applied');
      if (preview) {
        if (inCandidate && !inApplied) cell.classList.add('is-added');
        if (inApplied && !inCandidate) cell.classList.add('is-removed');
      }
      if (cell.classList.contains('is-added') && gapFrames.has(frame)) {
        cell.classList.add('has-picture-gap');
      }
      return cell;
    }));
    bracket.style.left = pct(candidate.start);
    bracket.style.width = pct(candidate.end - candidate.start);
    // The track scrolls for long reels while the bracket stays in the outer
    // rail, so mirror the track's horizontal scroll to keep both aligned.
    bracket.style.transform = `translateX(${track.scrollLeft}px)`;
    rail.setAttribute('aria-valuemin', '0');
    rail.setAttribute('aria-valuemax', String(reelFrames));
    rail.setAttribute('aria-valuenow', String(candidate.start));
    rail.setAttribute('aria-valuetext', `第 ${candidate.start} 格到第 ${candidate.end - 1} 格，共 ${candidate.end - candidate.start} 格`);
  }

  function clampWindow(next) {
    const maxSpan = 48;
    let { start, end } = next;
    start = Math.max(0, Math.min(reelFrames - 1, start));
    end = Math.max(start + 1, Math.min(reelFrames, end));
    if (end - start > maxSpan) end = start + maxSpan;
    return { start, end };
  }

  function frameAt(event) {
    const rect = track.getBoundingClientRect();
    // The track scrolls horizontally for long reels, so include scrollLeft and
    // measure against the full scrollable width rather than the visible width.
    const x = event.clientX - rect.left + track.scrollLeft;
    return Math.max(0, Math.min(reelFrames - 1, Math.floor((x / track.scrollWidth) * reelFrames)));
  }

  track.addEventListener('scroll', () => {
    bracket.style.transform = `translateX(${track.scrollLeft}px)`;
  });

  let drag = null;
  bracket.addEventListener('pointerdown', (event) => {
    const grip = event.target.closest('[data-grip]');
    if (!grip) return;
    event.preventDefault();
    bracket.setPointerCapture?.(event.pointerId);
    drag = { mode: grip.dataset.grip, start: candidate.start, end: candidate.end };
    bracket.classList.add('dragging');
  });

  bracket.addEventListener('pointermove', (event) => {
    if (!drag) return;
    const frame = frameAt(event);
    let next;
    if (drag.mode === 'start') {
      // The start edge sits on the selected frame; keep at least one frame and
      // never let the span exceed the station's 48-frame window limit.
      next = clampWindow({ start: frame, end: drag.end });
    } else if (drag.mode === 'end') {
      // The end edge is exclusive, so dropping the pointer on frame F ends the
      // window at F + 1.
      next = clampWindow({ start: drag.start, end: frame + 1 });
    } else {
      const span = drag.end - drag.start;
      const start = Math.max(0, Math.min(reelFrames - span, frame - Math.floor(span / 2)));
      next = { start, end: start + span };
    }
    if (next.start !== candidate.start || next.end !== candidate.end) {
      candidate = next;
      preview = null;
      render();
      onCandidate(candidate, false);
    }
  });

  function finishDrag(event) {
    if (!drag) return;
    bracket.releasePointerCapture?.(event.pointerId);
    drag = null;
    bracket.classList.remove('dragging');
    onCandidate(candidate, true);
  }
  bracket.addEventListener('pointerup', finishDrag);
  bracket.addEventListener('pointercancel', () => {
    if (!drag) return;
    drag = null;
    bracket.classList.remove('dragging');
    candidate = { ...applied };
    preview = null;
    render();
    onCandidate(candidate, true);
  });

  // Keyboard access: arrow keys move the focused edge, Home/End jump to limits.
  rail.addEventListener('keydown', (event) => {
    const step = event.shiftKey ? 4 : 1;
    let next = { ...candidate };
    switch (event.key) {
      case 'ArrowLeft': next.start -= step; break;
      case 'ArrowRight': next.end += step; break;
      case 'ArrowUp': next = { start: next.start, end: next.end + step }; break;
      case 'ArrowDown': next = { start: next.start - step, end: next.end }; break;
      case 'Home': next.start = 0; break;
      case 'End': next.end = reelFrames; break;
      default: return;
    }
    event.preventDefault();
    next = clampWindow(next);
    if (next.start === candidate.start && next.end === candidate.end) return;
    candidate = next;
    preview = null;
    render();
    onCandidate(candidate, true);
  });

  return {
    configure(frames) {
      reelFrames = frames;
    },
    setApplied(window) {
      applied = { start: window.start, end: window.end };
      candidate = { ...applied };
      preview = null;
      render();
    },
    setCandidate(window, previewData) {
      const next = clampWindow({ start: window.start, end: window.end });
      candidate = next;
      preview = previewData ?? null;
      render();
    },
    reset() {
      candidate = { ...applied };
      preview = null;
      render();
    },
    get candidate() {
      return { ...candidate };
    },
    get applied() {
      return { ...applied };
    },
  };
}
