import { Injectable, signal } from '@angular/core';

export interface ToastAction {
  label: string;
  run: () => void;
}

export interface Toast {
  kind: 'ok' | 'err';
  text: string;
  action?: ToastAction;
}

/** Shared transient toast state, rendered once by the shell. */
@Injectable({ providedIn: 'root' })
export class ToastService {
  readonly toast = signal<Toast | null>(null);
  private timer?: ReturnType<typeof setTimeout>;

  /** Shows a toast for 4 s, or 10 s with an action so there is time to use it. */
  show(kind: 'ok' | 'err', text: string, action?: ToastAction): void {
    this.clear();
    this.toast.set({ kind, text, action });
    this.timer = setTimeout(() => this.toast.set(null), action ? 10_000 : 4000);
  }

  runAction(): void {
    const action = this.toast()?.action;
    this.clear();
    action?.run();
  }

  clear(): void {
    clearTimeout(this.timer);
    this.toast.set(null);
  }
}
