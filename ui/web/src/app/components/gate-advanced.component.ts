import { Component, computed, model, signal } from '@angular/core';
import { FormsModule } from '@angular/forms';

/** Advanced gate settings of a gate connector contract (see internal/gatesync.Contract). */
export interface GateAdvanced {
  /** Phase: pre_run (before the agent turn), after_run (after STATUS: DONE, default), post_run. */
  when: string;
  /** Regex on the issue title: the gate only runs for matching issues (task-specific acceptance). */
  issueTitle: string;
  /** Files that must not change (tamper check), globs relative to the workspace. */
  protected: string[];
  /** Changed files must match one of these globs. */
  allowPaths: string[];
  runnerImage: string;
  denyNewDependencies: boolean;
  secretScan: boolean;
  /** Review flow when "Review erforderlich" is set: '' = Paperclip review stage, 'child' = legacy review issue. */
  reviewMode: string;
  /** Approval flow when "Human Approval" is set: '' = a human in DockWeave (default). */
  approvalBy: string;
  /** by "agent": DockWeave agent that decides (may live outside Paperclip). */
  approvalAgent: string;
  /** by "paperclip": 'board' (default) or a Paperclip agent id. */
  approvalPaperclip: string;
  /** '' = also raise the request in Paperclip (default); 'none' = keep it in DockWeave. */
  approvalPropagate: string;
  /** by "human": an accepted Paperclip board decision also counts. */
  approvalAcceptPaperclip: boolean;
}

export function emptyGateAdvanced(): GateAdvanced {
  return { when: '', issueTitle: '', protected: [], allowPaths: [], runnerImage: '', denyNewDependencies: false, secretScan: false, reviewMode: '', approvalBy: '', approvalAgent: '', approvalPaperclip: '', approvalPropagate: '', approvalAcceptPaperclip: false };
}

const strings = (v: unknown): string[] => (Array.isArray(v) ? v.filter((x): x is string => typeof x === 'string') : []);

export function gateAdvancedFromContract(g: Record<string, unknown> | null): GateAdvanced {
  if (!g) return emptyGateAdvanced();
  return {
    when: ['pre_run', 'after_run', 'post_run'].includes(String(g['when'] ?? '')) ? String(g['when']) : '',
    issueTitle: typeof g['issue_title'] === 'string' ? g['issue_title'] : '',
    protected: strings(g['protected']),
    allowPaths: strings(g['allow_paths']),
    runnerImage: typeof g['runner_image'] === 'string' ? g['runner_image'] : '',
    denyNewDependencies: !!g['deny_new_dependencies'],
    secretScan: !!g['secret_scan'],
    reviewMode: g['review_mode'] === 'child' ? 'child' : '',
    approvalBy: ['agent', 'paperclip'].includes(String(g['approval_by'] ?? '')) ? String(g['approval_by']) : '',
    approvalAgent: typeof g['approval_agent'] === 'string' ? g['approval_agent'] : '',
    approvalPaperclip: typeof g['approval_paperclip'] === 'string' ? g['approval_paperclip'] : '',
    approvalPropagate: g['approval_propagate'] === 'none' ? 'none' : '',
    approvalAcceptPaperclip: !!g['approval_accept_paperclip'],
  };
}

/** Writes the advanced settings into a contract (omitting defaults). */
export function applyGateAdvanced(contract: Record<string, unknown>, a: GateAdvanced): void {
  for (const key of ['when', 'issue_title', 'protected', 'allow_paths', 'runner_image', 'deny_new_dependencies', 'secret_scan', 'review_mode',
                     'approval_by', 'approval_agent', 'approval_paperclip', 'approval_propagate', 'approval_accept_paperclip']) {
    delete contract[key];
  }
  if (a.when) contract['when'] = a.when;
  if (a.issueTitle.trim()) contract['issue_title'] = a.issueTitle.trim();
  if (a.protected.length) contract['protected'] = a.protected;
  if (a.allowPaths.length) contract['allow_paths'] = a.allowPaths;
  if (a.runnerImage.trim()) contract['runner_image'] = a.runnerImage.trim();
  if (a.denyNewDependencies) contract['deny_new_dependencies'] = true;
  if (a.secretScan) contract['secret_scan'] = true;
  if (a.reviewMode === 'child') contract['review_mode'] = 'child';
  if (a.approvalBy === 'agent' || a.approvalBy === 'paperclip') contract['approval_by'] = a.approvalBy;
  if (a.approvalAgent.trim()) contract['approval_agent'] = a.approvalAgent.trim();
  if (a.approvalPaperclip.trim()) contract['approval_paperclip'] = a.approvalPaperclip.trim();
  if (a.approvalPropagate === 'none') contract['approval_propagate'] = 'none';
  if (a.approvalAcceptPaperclip) contract['approval_accept_paperclip'] = true;
}

/** Number of settings that differ from the defaults (badge on the summary). */
export function gateAdvancedCount(a: GateAdvanced): number {
  return [a.when, a.issueTitle.trim(), a.protected.length, a.allowPaths.length, a.runnerImage.trim(), a.denyNewDependencies, a.secretScan, a.reviewMode,
    a.approvalBy, a.approvalAgent.trim(), a.approvalPaperclip.trim(), a.approvalPropagate, a.approvalAcceptPaperclip]
    .filter(Boolean).length;
}

const lines = (text: string): string[] => text.split(/[\n,]/).map(s => s.trim()).filter(Boolean);

@Component({
  selector: 'dw-gate-advanced',
  standalone: true,
  imports: [FormsModule],
  template: `
    <details class="adv" [open]="count() > 0">
      <summary>Erweiterte Einstellungen @if (count()) { <span class="badge">{{ count() }}</span> }</summary>
      <div class="grid">
        <label>Phase
          <select [ngModel]="value().when" (ngModelChange)="patch({ when: $event })" [ngModelOptions]="{ standalone: true }">
            <option value="">nach STATUS: DONE (Standard)</option>
            <option value="pre_run">pre_run – vor dem Agentenlauf</option>
            <option value="after_run">after_run – nach STATUS: DONE</option>
            <option value="post_run">post_run – nach after_run</option>
          </select>
        </label>
        <label class="wide">Nur für Aufgaben (Issue-Titel, regulärer Ausdruck)
          <input [ngModel]="value().issueTitle" (ngModelChange)="patch({ issueTitle: $event })" [ngModelOptions]="{ standalone: true }"
                 placeholder="leer = jede Aufgabe; z. B. csvline|wordfreq" />
          <span class="hint">Aufgabenspezifische Abnahme: das Gate läuft nur, wenn der Titel passt (Groß-/Kleinschreibung egal). Der Agent bekommt die passenden Gates automatisch als Abnahmetext.</span>
        </label>
        @if (value().issueTitle.trim()) {
          <label class="wide">Test mit einem Titel
            <input [ngModel]="sample()" (ngModelChange)="sample.set($event)" [ngModelOptions]="{ standalone: true }" placeholder="Bench: implementiere tasks/csvline.py" />
            @switch (match()) {
              @case ('match') { <span class="ok">✓ Gate läuft für diese Aufgabe</span> }
              @case ('no') { <span class="muted">– Gate läuft für diese Aufgabe nicht</span> }
              @case ('invalid') { <span class="err">✕ ungültiger Ausdruck</span> }
            }
          </label>
        }
        <label class="wide">Geschützte Dateien (dürfen sich nicht ändern; Glob, je Zeile oder mit Komma)
          <textarea rows="2" [ngModel]="value().protected.join('\\n')" (ngModelChange)="patch({ protected: lines($event) })" [ngModelOptions]="{ standalone: true }" placeholder="tests/**"></textarea>
        </label>
        <label class="wide">Erlaubte Änderungen (Glob; leer = alles)
          <textarea rows="2" [ngModel]="value().allowPaths.join('\\n')" (ngModelChange)="patch({ allowPaths: lines($event) })" [ngModelOptions]="{ standalone: true }" placeholder="tasks/**&#10;results/**"></textarea>
        </label>
        <label>Runner-Image
          <input [ngModel]="value().runnerImage" (ngModelChange)="patch({ runnerImage: $event })" [ngModelOptions]="{ standalone: true }" placeholder="node:22-bookworm" />
        </label>
        <label>Review-Ablauf (bei „Review erforderlich“)
          <select [ngModel]="value().reviewMode" (ngModelChange)="patch({ reviewMode: $event })" [ngModelOptions]="{ standalone: true }">
            <option value="">Paperclip-Review-Stufe (empfohlen)</option>
            <option value="child">Review-Child-Issue + VERDICT-Kommentar (alt)</option>
          </select>
          <span class="hint">Stufe: Nach grünem Gate geht das Issue in Paperclip automatisch an den Reviewer des Teams; FAIL schickt es mit Begründung zurück.</span>
        </label>
        <label>Freigabe durch (bei „Human Approval“)
          <select [ngModel]="value().approvalBy" (ngModelChange)="patch({ approvalBy: $event })" [ngModelOptions]="{ standalone: true }">
            <option value="">Mensch in DockWeave (Standard)</option>
            <option value="agent">DockWeave-Agent (auch außerhalb Paperclips)</option>
            <option value="paperclip">Freigabe-Stufe in Paperclip</option>
          </select>
          <span class="hint">Der Daemon akzeptiert eine Agenten-/Paperclip-Freigabe nur, wenn die Gate-Config genau diesen Freigeber nennt.</span>
        </label>
        @if (value().approvalBy === 'agent') {
          <label>Freigabe-Agent
            <input [ngModel]="value().approvalAgent" (ngModelChange)="patch({ approvalAgent: $event })" [ngModelOptions]="{ standalone: true }" placeholder="approver" />
            <span class="hint">Der Agent antwortet mit APPROVAL: APPROVE|REJECT und REASON.</span>
          </label>
        }
        @if (value().approvalBy === 'paperclip') {
          <label>Freigeber in Paperclip
            <input [ngModel]="value().approvalPaperclip" (ngModelChange)="patch({ approvalPaperclip: $event })" [ngModelOptions]="{ standalone: true }" placeholder="board oder Paperclip-Agenten-ID" />
          </label>
        } @else {
          <label>Anfrage zusätzlich in Paperclip
            <select [ngModel]="value().approvalPropagate" (ngModelChange)="patch({ approvalPropagate: $event })" [ngModelOptions]="{ standalone: true }">
              <option value="">ja, auf dem Board anzeigen (Standard)</option>
              <option value="none">nein, nur in DockWeave</option>
            </select>
          </label>
          @if (value().approvalBy === '') {
            <label class="check"><input type="checkbox" [ngModel]="value().approvalAcceptPaperclip" (ngModelChange)="patch({ approvalAcceptPaperclip: $event })" [ngModelOptions]="{ standalone: true }" /> Board-Entscheidung in Paperclip zählt ebenfalls</label>
          }
        }
        <label class="check"><input type="checkbox" [ngModel]="value().denyNewDependencies" (ngModelChange)="patch({ denyNewDependencies: $event })" [ngModelOptions]="{ standalone: true }" /> Keine neuen Abhängigkeiten</label>
        <label class="check"><input type="checkbox" [ngModel]="value().secretScan" (ngModelChange)="patch({ secretScan: $event })" [ngModelOptions]="{ standalone: true }" /> Secret-Scan geänderter Dateien</label>
      </div>
      <p class="hint">Geschützte Dateien, erlaubte Pfade, Runner-Image, Abhängigkeits- und Secret-Prüfung gelten für alle Gates desselben Workspaces (der strengste Wert gewinnt).</p>
    </details>
  `,
  styles: [`
    :host { display:block; grid-column: 1 / -1; }
    .adv { border:1px solid #30363d; border-radius:6px; padding:.35rem .6rem; background:#0d1117; }
    summary { cursor:pointer; color:#58a6ff; font-size:.78rem; }
    .badge { margin-left:.3rem; padding:0 .35rem; border-radius:8px; background:#1f6feb33; border:1px solid #1f6feb; font-size:.68rem; }
    .grid { display:grid; grid-template-columns:repeat(auto-fill, minmax(220px, 1fr)); gap:.4rem .7rem; margin-top:.5rem; }
    label { display:flex; flex-direction:column; gap:.2rem; font-size:.72rem; color:#8b949e; }
    label.wide { grid-column:1 / -1; }
    label.check { flex-direction:row; align-items:center; gap:.4rem; color:#c9d1d9; }
    .hint { font-size:.68rem; color:#8b949e; margin:.2rem 0 0; }
    .ok { color:#3fb950; font-size:.72rem; } .err { color:#f85149; font-size:.72rem; } .muted { color:#8b949e; font-size:.72rem; }
  `],
})
export class GateAdvancedComponent {
  readonly value = model.required<GateAdvanced>();
  readonly sample = signal('');
  readonly count = computed(() => gateAdvancedCount(this.value()));
  readonly match = computed<'match' | 'no' | 'invalid' | ''>(() => {
    const pattern = this.value().issueTitle.trim();
    const title = this.sample().trim();
    if (!pattern || !title) return '';
    try {
      return new RegExp(pattern, 'i').test(title) ? 'match' : 'no';
    } catch {
      return 'invalid';
    }
  });
  readonly lines = lines;

  patch(p: Partial<GateAdvanced>): void {
    this.value.set({ ...this.value(), ...p });
  }
}
