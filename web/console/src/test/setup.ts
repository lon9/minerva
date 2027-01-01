import { initializeI18n } from "@minerva/i18n";

// Components under test call useTranslation; without this they render raw keys.
initializeI18n();

// jsdom lacks these; Radix (Select, DropdownMenu, Tooltip) and cmdk call them.
class ResizeObserverStub {
  observe() {}
  unobserve() {}
  disconnect() {}
}
globalThis.ResizeObserver ??= ResizeObserverStub as unknown as typeof ResizeObserver;
Element.prototype.scrollIntoView ??= () => {};
Element.prototype.hasPointerCapture ??= () => false;
Element.prototype.releasePointerCapture ??= () => {};
