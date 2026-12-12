import { useRef, type PointerEvent, type MouseEvent } from 'react';

const interactive = 'button, input, textarea, select, a, label, summary, [role], [contenteditable], [tabindex], .wails-no-drag, .select-text, .cursor-pointer';

// 只在越过抖动阈值时交给原生移动循环，窗口移动期间不跨桥发送坐标。
export function useWindowDrag(pill = false) {
  const start = useRef<{ id: number; x: number; y: number } | null>(null);
  const moved = useRef(false);
  const reset = () => { start.current = null; };
  return {
    onPointerDown(e: PointerEvent<HTMLElement>) {
      reset();
      moved.current = false;
      if (e.button !== 0 || e.pointerType === 'touch' || !(e.target instanceof Element)) return;
      if (!pill && (e.target.closest(interactive) || !e.target.closest('header, main'))) return;
      // 为滚动条保留原生命中区，滚轮也始终由浏览器处理。
      for (let node: Element | null = e.target; node; node = node.parentElement) {
        if (!(node instanceof HTMLElement)) continue;
        const rect = node.getBoundingClientRect();
        if ((node.scrollHeight > node.clientHeight && e.clientX >= rect.right - Math.max(8, node.offsetWidth - node.clientWidth)) ||
            (node.scrollWidth > node.clientWidth && e.clientY >= rect.bottom - Math.max(8, node.offsetHeight - node.clientHeight))) return;
      }
      start.current = { id: e.pointerId, x: e.screenX, y: e.screenY };
      e.currentTarget.setPointerCapture?.(e.pointerId);
    },
    onPointerMove(e: PointerEvent<HTMLElement>) {
      const origin = start.current;
      if (!origin || origin.id !== e.pointerId) return;
      if (e.buttons !== 1) return reset();
      if (Math.hypot(e.screenX - origin.x, e.screenY - origin.y) < 4) return;
      reset();
      moved.current = true;
      if (pill) void window.go?.main?.App?.DragPill?.();
      else window.WailsInvoke?.('drag');
    },
    onPointerUp: reset,
    onPointerCancel: reset,
    onLostPointerCapture: reset,
    onClickCapture(e: MouseEvent<HTMLElement>) {
      if (moved.current && e.detail !== 0) {
        e.preventDefault();
        e.stopPropagation();
      }
      moved.current = false;
    },
  };
}
