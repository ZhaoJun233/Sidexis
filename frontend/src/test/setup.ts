import '@testing-library/jest-dom/vitest';

// 当前测试环境未提供指针事件，鼠标事件保留手势测试需要的坐标与按键。
if (!window.PointerEvent) window.PointerEvent = MouseEvent as typeof PointerEvent;
