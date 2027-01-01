import { ChangeDetectorRef, Component, ElementRef, inject, signal, viewChild } from '@angular/core';

export interface Confirmation {
  title: string;
  text: string;
  confirm: string; // label of the confirming button, naming the action
}

/** Modal question; ask() resolves to true only if the user confirms. */
@Component({
  selector: 'app-confirm-dialog',
  template: `
    <dialog #dialog aria-labelledby="confirm-title" aria-describedby="confirm-text" (close)="closed()">
      <h3 id="confirm-title">{{ question()?.title }}</h3>
      <p id="confirm-text">{{ question()?.text }}</p>
      <div class="actions">
        <button type="button" autofocus (click)="dialog.close()">Abbrechen</button>
        <button type="button" class="primary" (click)="dialog.close('yes')">{{ question()?.confirm }}</button>
      </div>
    </dialog>
  `,
  styles: `
    dialog {
      width: min(400px, calc(100vw - 32px)); padding: 20px; color: var(--text); background: var(--surface);
      border: 1px solid var(--border); border-radius: var(--radius); box-shadow: 0 12px 40px rgb(0 0 0 / 30%);
    }
    dialog::backdrop { background: rgb(0 0 0 / 50%); }
    h3 { font-size: 17px; margin-bottom: 8px; }
    p { color: var(--muted); }
    .actions { display: flex; justify-content: flex-end; flex-wrap: wrap; gap: 10px; margin-top: 20px; }
    .actions button { min-height: 44px; padding: 6px 16px; justify-content: center; }
    @media (max-width: 520px) { .actions button { flex: 1 1 auto; } }
  `,
})
export class ConfirmDialog {
  protected readonly question = signal<Confirmation | null>(null);
  private readonly dialog = viewChild.required<ElementRef<HTMLDialogElement>>('dialog');
  private readonly changes = inject(ChangeDetectorRef);
  private resolve?: (ok: boolean) => void;

  ask(question: Confirmation): Promise<boolean> {
    const dialog = this.dialog().nativeElement;
    if (dialog.open) return Promise.resolve(false);
    this.question.set(question);
    this.changes.detectChanges(); // the text must be in place before the dialog is announced
    dialog.returnValue = '';
    dialog.showModal();
    return new Promise((resolve) => (this.resolve = resolve));
  }

  protected closed(): void {
    this.resolve?.(this.dialog().nativeElement.returnValue === 'yes');
    this.resolve = undefined;
  }
}
