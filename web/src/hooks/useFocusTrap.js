import { useEffect, useRef } from 'react';

/**
 * WCAG modal focus trap.
 *
 * - Keeps Tab / Shift+Tab inside the container.
 * - Moves initial focus to the element matching `initialFocusSelector`
 *   (or the first focusable, or the container).
 * - Restores focus to the previously active element on unmount.
 * - Binds Escape → `onEscape` callback if provided.
 *
 * Typical usage:
 *   const trapRef = useFocusTrap({ enabled: isOpen, onEscape: handleClose });
 *   <div ref={trapRef} role="dialog" aria-modal="true" … />
 */
export function useFocusTrap({
  enabled = true,
  initialFocusSelector = null,
  onEscape = null,
  restoreFocus = true,
  clickOutsideToEscape = false,
} = {}) {
  const ref = useRef(null);
  const previousActiveRef = useRef(null);
  const escapeHandlerRef = useRef(onEscape);
  escapeHandlerRef.current = onEscape;

  useEffect(() => {
    if (!enabled) return;
    const container = ref.current;
    if (!container) return;

    previousActiveRef.current = document.activeElement;
    const trySelect = (selector) => {
      if (!selector) return null;
      try { return container.querySelector(selector); } catch { return null; }
    };

    const focusables = Array.from(
      container.querySelectorAll(
        'a[href], area[href], input:not([disabled]):not([type="hidden"]), select:not([disabled]), textarea:not([disabled]), button:not([disabled]), iframe, object, embed, [tabindex="0"], [contenteditable], audio[controls], video[controls], summary'
      )
    ).filter((el) => !el.hasAttribute('hidden') && el.getAttribute('aria-hidden') !== 'true' && el.offsetParent !== null);

    const first = trySelect(initialFocusSelector) || focusables[0] || container;
    // eslint-disable-next-line @typescript-eslint/no-unused-expressions
    first?.focus?.();

    const handleKey = (e) => {
      if (e.key === 'Escape') {
        e.stopPropagation();
        if (escapeHandlerRef.current) escapeHandlerRef.current(e);
        return;
      }
      if (e.key !== 'Tab') return;
      if (!focusables.length) {
        e.preventDefault();
        container.focus?.();
        return;
      }
      const active = document.activeElement;
      const firstEl = focusables[0];
      const lastEl = focusables[focusables.length - 1];
      if (e.shiftKey && active === firstEl) {
        e.preventDefault();
        lastEl.focus();
      } else if (!e.shiftKey && active === lastEl) {
        e.preventDefault();
        firstEl.focus();
      }
    };

    const handleMouseDown = (e) => {
      if (!clickOutsideToEscape) return;
      if (container && !container.contains(e.target)) {
        if (escapeHandlerRef.current) escapeHandlerRef.current(e);
      }
    };

    document.addEventListener('keydown', handleKey);
    if (clickOutsideToEscape) {
      document.addEventListener('mousedown', handleMouseDown);
    }

    return () => {
      document.removeEventListener('keydown', handleKey);
      document.removeEventListener('mousedown', handleMouseDown);
      if (restoreFocus) {
        const prev = previousActiveRef.current;
        if (prev && typeof prev.focus === 'function') {
          try { prev.focus({ preventScroll: true }); } catch { /* ignore */ }
        }
      }
    };
  }, [enabled, initialFocusSelector, restoreFocus, clickOutsideToEscape]);

  return ref;
}

export default useFocusTrap;
