import { Component, OnInit, computed, inject, signal } from '@angular/core';
import { DatePipe, DecimalPipe } from '@angular/common';
import { FormsModule } from '@angular/forms';
import { GateBaselineView, GateRunView, GateService } from '../core/services/gate.service';
import { ApiService } from '../core/api.service';
import { Store } from '../core/store';

interface GateStat {
  id: string;
  runs: number;
  passed: number;
  failed: number;
  error: number;
  avgMs: number;
  last: string;
  lastAt: string;
}

const basename = (p: string): string => p.split('/').filter(Boolean).pop() ?? p;

// Extended analysis of the deterministic gate runs: filters, pass rate per
// gate, every run with its results, issue scope, tamper, diff and budget.
@Component({
  selector: 'dw-gate-analysis',
  standalone: true,
  imports: [DatePipe, DecimalPipe, FormsModule],
  template: `
    <section class="gates">
      <div class="head">
        <h3>Gate-Analyse</h3>
        <span class="muted">deterministische Prüfungen in der Sandbox, nach Agent, Aufgabe und Gate</span>
        <span class="spacer"></span>
        <button class="small" (click)="load()" [disabled]="busy()">{{ busy() ? 'lädt …' : 'Aktualisieren' }}</button>
      </div>
      @if (error()) { <div class="notice error">{{ error() }}</div> }

      <div class="filters">
        <label>Workspace
          <select [(ngModel)]="workspace" (ngModelChange)="load()" name="gaWs">
            <option value="">alle</option>
            @for (w of workspaces(); track w) { <option [value]="w">{{ wsLabel(w) }}</option> }
          </select>
        </label>
        <label>Status
          <select [ngModel]="status()" (ngModelChange)="status.set($event)" name="gaStatus">
            <option value="">alle</option><option value="passed">passed</option><option value="failed">failed</option>
            <option value="error">error</option><option value="skipped">skipped</option>
          </select>
        </label>
        <label>Gate
          <select [ngModel]="gate()" (ngModelChange)="gate.set($event)" name="gaGate">
            <option value="">alle</option>
            @for (g of gateIds(); track g) { <option [value]="g">{{ g }}</option> }
          </select>
        </label>
        <label>Agent
          <select [ngModel]="agent()" (ngModelChange)="agent.set($event)" name="gaAgent">
            <option value="">alle</option>
            @for (a of agentIds(); track a) { <option [value]="a">{{ agentName(a) }}</option> }
          </select>
        </label>
        <label>Issue enthält <input [ngModel]="issue()" (ngModelChange)="issue.set($event)" name="gaIssue" placeholder="z. B. LOK-1" /></label>
        <label>Anzahl
          <select [(ngModel)]="limit" (ngModelChange)="load()" name="gaLimit">
            <option [ngValue]="50">50</option><option [ngValue]="200">200</option><option [ngValue]="500">500</option>
          </select>
        </label>
      </div>

      @if (workspace) {
        <details class="baseline" [open]="!baseline()">
          <summary>
            Baseline geschützter Dateien:
            @if (baseline(); as b) { <span class="ok">festgeschrieben</span> <span class="muted">{{ b.created_at | date:'short' }} · {{ b.actor || '–' }} · {{ fileCount(b) }} Dateien</span> }
            @else { <span class="muted">nicht festgeschrieben</span> }
          </summary>
          <p class="muted">Festgeschriebene Dateien (eingebaute Liste wie gates.json, package.json, go.mod … plus <code>protected</code> der Gates) dürfen sich danach nicht mehr ändern – auch nicht, bevor ein Agent <code>STATUS: DONE</code> meldet. Jede Abweichung lässt jeden Gate-Lauf als Manipulation scheitern. Die Prüfsummen liegen im Daemon, nicht im Workspace.</p>
          <div class="actions">
            <input [(ngModel)]="pinNote" name="gaPinNote" placeholder="Notiz (z. B. Tests freigegeben)" />
            <button class="small primary" (click)="pin()" [disabled]="busy()">{{ baseline() ? 'Neu festschreiben' : 'Baseline festschreiben' }}</button>
            @if (baseline()) { <button class="small danger" (click)="unpin()" [disabled]="busy()">Aufheben</button> }
          </div>
          @if (baseline(); as b) {
            <details><summary class="muted">{{ fileCount(b) }} Dateien</summary>
              <ul class="files">@for (f of files(b); track f) { <li class="mono">{{ f }}</li> }</ul>
            </details>
          }
        </details>
      }

      <div class="cards">
        <div class="card"><div class="label">Läufe</div><div class="value">{{ filtered().length }}</div></div>
        <div class="card"><div class="label">Bestanden</div><div class="value" [class.ok]="passRate() >= 0.8">{{ passRate() * 100 | number:'1.0-0' }} %</div></div>
        <div class="card"><div class="label">Fehlgeschlagen</div><div class="value" [class.bad]="count('failed')">{{ count('failed') }}</div></div>
        <div class="card"><div class="label">Fehler (Setup/Konfig)</div><div class="value" [class.bad]="count('error')">{{ count('error') }}</div></div>
        <div class="card"><div class="label">Manipulation</div><div class="value" [class.bad]="tamper()">{{ tamper() }}</div></div>
        <div class="card"><div class="label">aufgabenbezogen</div><div class="value small">{{ scoped() }} Läufe</div></div>
        <div class="card"><div class="label">Ø Dauer</div><div class="value small">{{ avgMs() | number:'1.0-0' }} ms</div></div>
      </div>

      <h4>Pro Gate</h4>
      <table>
        <thead><tr><th>Gate</th><th>Läufe</th><th>Quote</th><th>passed</th><th>failed</th><th>error</th><th>Ø ms</th><th>zuletzt</th></tr></thead>
        <tbody>
          @for (g of perGate(); track g.id) {
            <tr (click)="gate.set(gate() === g.id ? '' : g.id)" [class.sel]="gate() === g.id">
              <td class="mono">{{ g.id }}</td><td>{{ g.runs }}</td>
              <td><div class="bar"><span [style.width.%]="g.runs ? g.passed / g.runs * 100 : 0"></span></div> {{ (g.runs ? g.passed / g.runs * 100 : 0) | number:'1.0-0' }} %</td>
              <td>{{ g.passed }}</td><td [class.bad]="g.failed">{{ g.failed }}</td><td [class.bad]="g.error">{{ g.error }}</td>
              <td>{{ g.avgMs | number:'1.0-0' }}</td>
              <td><span class="st" [class]="g.last">{{ g.last }}</span> <span class="muted">{{ g.lastAt | date:'short' }}</span></td>
            </tr>
          }
          @if (!perGate().length) { <tr><td colspan="8" class="muted">Keine Gate-Ergebnisse im Filter.</td></tr> }
        </tbody>
      </table>

      <h4>Läufe</h4>
      <table>
        <thead><tr><th>Zeit</th><th>Workspace</th><th>Issue</th><th>Agent</th><th>Status</th><th>Gates</th><th>Dauer</th><th>Hinweise</th></tr></thead>
        <tbody>
          @for (r of filtered(); track r.id) {
            <tr class="run" (click)="toggle(r.id)" [class.sel]="open() === r.id">
              <td>{{ r.started_at | date:'short' }}</td>
              <td class="mono">{{ base(r.workspace) }}</td>
              <td class="mono">{{ r.issue_id || '–' }}</td>
              <td>{{ agentName(r.upstream_agent_id || '') }}</td>
              <td><span class="st" [class]="r.status">{{ r.status }}</span></td>
              <td>{{ r.passed }}/{{ r.gates }}</td>
              <td>{{ r.duration_ms | number:'1.0-0' }} ms</td>
              <td>
                @if (r.tamper) { <span class="flag bad">Manipulation</span> }
                @if (isScoped(r)) { <span class="flag">aufgabenbezogen</span> }
                @if (r.diff?.secrets?.length) { <span class="flag bad">Secret</span> }
                @if (r.diff?.new_dependencies?.length) { <span class="flag warn">neue Abh.</span> }
                @if (r.budget?.exceeded) { <span class="flag bad">Budget</span> }
              </td>
            </tr>
            @if (open() === r.id) {
              <tr class="detail"><td colspan="8">
                @if (r.reason) { <p><b>Grund:</b> {{ r.reason }}</p> }
                @for (res of r.results || []; track res.id) {
                  <div class="res">
                    <span class="st" [class]="res.status">{{ res.status }}</span>
                    <span class="mono">{{ res.id }}</span>
                    <span class="muted">exit {{ res.exit ?? '–' }} · {{ res.duration_ms ?? 0 }} ms</span>
                    @if (res.command) { <code>{{ res.command }}</code> }
                    @if (res.reason) { <span class="muted">{{ res.reason }}</span> }
                    @if (res.output) { <pre>{{ res.output }}</pre> }
                  </div>
                }
                @for (w of r.warnings || []; track $index) { <p class="muted">⚠ {{ w }}</p> }
                @if (r.diff?.changed?.length) { <p><b>Geändert:</b> <span class="mono">{{ r.diff?.changed?.join(', ') }}</span></p> }
                @if (r.diff?.out_of_scope?.length) { <p class="bad"><b>Außerhalb erlaubter Pfade:</b> {{ r.diff?.out_of_scope?.join(', ') }}</p> }
                @if (r.budget) { <p class="muted">Budget: {{ r.budget.cost_day_usd ?? 0 | number:'1.2-2' }} / {{ r.budget.max_cost_day_usd ?? '–' }} USD · {{ r.budget.requests_day ?? 0 }} Anfragen</p> }
                <details><summary>Rohdaten (JSON)</summary><pre>{{ json(r) }}</pre></details>
              </td></tr>
            }
          }
          @if (!filtered().length) { <tr><td colspan="8" class="muted">Keine Läufe im Filter.</td></tr> }
        </tbody>
      </table>
    </section>
  `,
  styles: [`
    .gates { margin-top:1rem; }
    .head { display:flex; align-items:baseline; gap:.6rem; flex-wrap:wrap; }
    h3 { margin:0; font-size:1rem; color:#58a6ff; }
    h4 { margin:1rem 0 .4rem; font-size:.76rem; text-transform:uppercase; letter-spacing:.05em; color:#8b949e; }
    .spacer { flex:1; }
    .muted { color:#8b949e; font-size:.72rem; }
    .filters { display:flex; flex-wrap:wrap; gap:.5rem .8rem; margin:.6rem 0; }
    .filters label { display:flex; flex-direction:column; gap:.15rem; font-size:.7rem; color:#8b949e; }
    .cards { display:grid; grid-template-columns:repeat(auto-fill, minmax(140px, 1fr)); gap:.5rem; }
    .card { background:#161b22; border:1px solid #30363d; border-radius:6px; padding:.5rem .7rem; }
    .card .label { font-size:.68rem; color:#8b949e; } .card .value { font-size:1.2rem; } .card .value.small { font-size:.85rem; }
    .ok { color:#3fb950; } .bad { color:#f85149; }
    table { width:100%; border-collapse:collapse; font-size:.74rem; }
    th, td { text-align:left; padding:.3rem .4rem; border-bottom:1px solid #21262d; vertical-align:top; }
    th { color:#8b949e; font-weight:500; }
    tbody tr { cursor:pointer; } tr.sel, tr.run:hover { background:#11263b; } tr.detail { cursor:default; background:#0d1117; }
    .mono { font-family:ui-monospace, monospace; }
    .bar { display:inline-block; width:60px; height:6px; background:#21262d; border-radius:3px; vertical-align:middle; }
    .bar span { display:block; height:100%; background:#3fb950; border-radius:3px; }
    .st { padding:0 .35rem; border-radius:4px; border:1px solid #30363d; font-size:.68rem; }
    .st.passed { color:#3fb950; border-color:#238636; } .st.failed, .st.error { color:#f85149; border-color:#da3633; } .st.skipped { color:#8b949e; }
    .flag { margin-right:.25rem; padding:0 .3rem; border-radius:4px; border:1px solid #1f6feb; color:#58a6ff; font-size:.66rem; }
    .flag.bad { border-color:#da3633; color:#f85149; } .flag.warn { border-color:#9e6a03; color:#d29922; }
    .res { margin:.35rem 0; display:flex; flex-wrap:wrap; gap:.4rem; align-items:baseline; }
    pre { width:100%; margin:.2rem 0; max-height:220px; overflow:auto; background:#010409; border:1px solid #21262d; border-radius:4px; padding:.4rem; font-size:.68rem; white-space:pre-wrap; }
    code { font-size:.7rem; }
    .small { padding:.15rem .45rem; font-size:.72rem; }
    .baseline { margin:.4rem 0 .7rem; border:1px solid #30363d; border-radius:6px; padding:.4rem .6rem; background:#0d1117; font-size:.76rem; }
    .baseline summary { cursor:pointer; }
    .actions { display:flex; gap:.4rem; align-items:center; flex-wrap:wrap; margin:.3rem 0; }
    .actions input { min-width:240px; }
    .primary { background:#238636; border-color:#2ea043; color:#fff; } .danger { color:#f85149; }
    .files { columns:2; margin:.3rem 0; padding-left:1rem; font-size:.7rem; }
    .notice.error { padding:.4rem .6rem; background:#3d1114; border:1px solid #f85149; border-radius:6px; font-size:.76rem; }
  `],
})
export class GateAnalysisComponent implements OnInit {
  private readonly gates = inject(GateService);
  private readonly store = inject(Store);
  private readonly api = inject(ApiService);

  readonly runs = signal<GateRunView[]>([]);
  readonly busy = signal(false);
  readonly error = signal('');
  readonly status = signal('');
  readonly gate = signal('');
  readonly agent = signal('');
  readonly issue = signal('');
  readonly open = signal('');
  workspace = '';
  limit = 200;
  pinNote = '';
  readonly baseline = signal<GateBaselineView | null>(null);
  readonly registered = signal<{ name: string; host_path: string }[]>([]);

  readonly workspaces = computed(() => [...new Set([...this.registered().map(w => w.host_path), ...this.runs().map(r => r.workspace)].filter(Boolean))].sort());
  readonly agentIds = computed(() => [...new Set(this.runs().map(r => r.upstream_agent_id || '').filter(Boolean))].sort());
  readonly gateIds = computed(() => [...new Set(this.runs().flatMap(r => (r.results || []).map(x => x.id)))].sort());

  readonly filtered = computed(() => {
    const st = this.status(), g = this.gate(), a = this.agent(), iss = this.issue().trim().toLowerCase();
    return this.runs().filter(r =>
      (!st || r.status === st) &&
      (!g || (r.results || []).some(x => x.id === g)) &&
      (!a || r.upstream_agent_id === a) &&
      (!iss || (r.issue_id || '').toLowerCase().includes(iss)));
  });

  readonly perGate = computed<GateStat[]>(() => {
    const m = new Map<string, GateStat & { totalMs: number }>();
    // runs are newest first: the first result seen per gate is the latest
    for (const r of this.filtered()) {
      for (const x of r.results || []) {
        if (this.gate() && x.id !== this.gate()) continue;
        let s = m.get(x.id);
        if (!s) {
          s = { id: x.id, runs: 0, passed: 0, failed: 0, error: 0, avgMs: 0, totalMs: 0, last: x.status, lastAt: r.started_at || '' };
          m.set(x.id, s);
        }
        s.runs++;
        s.totalMs += x.duration_ms || 0;
        if (x.status === 'passed') s.passed++;
        else if (x.status === 'failed') s.failed++;
        else if (x.status === 'error') s.error++;
      }
    }
    return [...m.values()].map(s => ({ ...s, avgMs: s.runs ? s.totalMs / s.runs : 0 })).sort((a, b) => a.id.localeCompare(b.id));
  });

  readonly passRate = computed(() => {
    const decided = this.filtered().filter(r => r.status !== 'skipped');
    return decided.length ? decided.filter(r => r.status === 'passed').length / decided.length : 0;
  });
  readonly tamper = computed(() => this.filtered().filter(r => r.tamper).length);
  readonly scoped = computed(() => this.filtered().filter(r => this.isScoped(r)).length);
  readonly avgMs = computed(() => {
    const f = this.filtered();
    return f.length ? f.reduce((n, r) => n + (r.duration_ms || 0), 0) / f.length : 0;
  });

  ngOnInit(): void {
    this.api.workspaces().subscribe({ next: ws => this.registered.set(ws ?? []), error: () => {} });
    this.load();
  }

  load(): void {
    this.loadBaseline();
    this.busy.set(true);
    this.error.set('');
    this.gates.runs(this.workspace, this.limit).subscribe({
      next: r => { this.runs.set(r?.runs ?? []); this.busy.set(false); },
      error: e => { this.error.set(e?.error?.error || e?.message || 'Gate-Läufe nicht abrufbar'); this.busy.set(false); },
    });
  }

  loadBaseline(): void {
    this.baseline.set(null);
    if (!this.workspace) return;
    this.gates.baseline(this.workspace).subscribe({ next: b => this.baseline.set(b), error: () => this.baseline.set(null) });
  }

  pin(): void {
    this.busy.set(true);
    this.gates.pinBaseline(this.workspace, this.pinNote.trim()).subscribe({
      next: b => { this.baseline.set(b); this.pinNote = ''; this.busy.set(false); },
      error: e => { this.error.set(e?.error?.error || e?.message || 'Baseline fehlgeschlagen'); this.busy.set(false); },
    });
  }

  unpin(): void {
    if (!confirm('Baseline aufheben? Danach werden Änderungen an geschützten Dateien vor dem Lauf nicht mehr erkannt.')) return;
    this.busy.set(true);
    this.gates.unpinBaseline(this.workspace).subscribe({
      next: () => { this.baseline.set(null); this.busy.set(false); },
      error: e => { this.error.set(e?.error?.error || e?.message || 'Aufheben fehlgeschlagen'); this.busy.set(false); },
    });
  }

  fileCount(b: GateBaselineView): number {
    return Object.keys(b.hashes || {}).length;
  }

  files(b: GateBaselineView): string[] {
    return Object.keys(b.hashes || {}).sort();
  }

  wsLabel(path: string): string {
    const reg = this.registered().find(w => w.host_path === path);
    return reg ? `${reg.name} (${basename(path)})` : basename(path);
  }

  count(status: string): number {
    return this.filtered().filter(r => r.status === status).length;
  }

  isScoped(r: GateRunView): boolean {
    return (r.warnings || []).some(w => w.startsWith('gates for other issues not run'));
  }

  agentName(id: string): string {
    if (!id) return '–';
    const a = this.store.agents().find(x => x.id === id);
    return a ? (a.display_name ? `${a.display_name} (${a.name})` : a.name) : id;
  }

  base(p: string): string {
    return basename(p);
  }

  toggle(id: string): void {
    this.open.set(this.open() === id ? '' : id);
  }

  json(r: GateRunView): string {
    return JSON.stringify(r, null, 2);
  }
}
