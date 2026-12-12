import type { MouseEvent } from 'react';

type ResizeDirection =
  | 'n-resize'
  | 's-resize'
  | 'e-resize'
  | 'w-resize'
  | 'ne-resize'
  | 'nw-resize'
  | 'se-resize'
  | 'sw-resize';

// 无边框窗口 8 向边缘缩放热区：直接触发 Wails 原生 WM_NCLBUTTONDOWN 缩放，避免 DPI 或子元素指针样式遮挡
export function ResizeHandles() {
  const startResize = (dir: ResizeDirection) => (e: MouseEvent) => {
    if (e.button !== 0) {
      return;
    }
    e.preventDefault();
    e.stopPropagation();
    window.WailsInvoke?.(`resize:${dir}`);
  };

  return (
    <>
      {/* 四条边缩放热区 */}
      <div
        aria-hidden="true"
        onMouseDown={startResize('n-resize')}
        className="wails-no-drag fixed top-0 right-2.5 left-2.5 z-50 h-1.5 cursor-ns-resize"
      />
      <div
        aria-hidden="true"
        onMouseDown={startResize('s-resize')}
        className="wails-no-drag fixed right-2.5 bottom-0 left-2.5 z-50 h-1.5 cursor-ns-resize"
      />
      <div
        aria-hidden="true"
        onMouseDown={startResize('w-resize')}
        className="wails-no-drag fixed top-2.5 bottom-2.5 left-0 z-50 w-1.5 cursor-ew-resize"
      />
      <div
        aria-hidden="true"
        onMouseDown={startResize('e-resize')}
        className="wails-no-drag fixed top-2.5 right-0 bottom-2.5 z-50 w-1.5 cursor-ew-resize"
      />

      {/* 四个角缩放热区 */}
      <div
        aria-hidden="true"
        onMouseDown={startResize('nw-resize')}
        className="wails-no-drag fixed top-0 left-0 z-50 h-2.5 w-2.5 cursor-nwse-resize"
      />
      <div
        aria-hidden="true"
        onMouseDown={startResize('ne-resize')}
        className="wails-no-drag fixed top-0 right-0 z-50 h-2.5 w-2.5 cursor-nesw-resize"
      />
      <div
        aria-hidden="true"
        onMouseDown={startResize('sw-resize')}
        className="wails-no-drag fixed bottom-0 left-0 z-50 h-2.5 w-2.5 cursor-nesw-resize"
      />
      <div
        aria-hidden="true"
        onMouseDown={startResize('se-resize')}
        className="wails-no-drag fixed right-0 bottom-0 z-50 h-2.5 w-2.5 cursor-nwse-resize"
      />
    </>
  );
}
