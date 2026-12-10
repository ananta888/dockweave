import { Component, OnInit, computed, inject, signal } from '@angular/core';
import { FormsModule } from '@angular/forms';
import { firstValueFrom } from 'rxjs';
import { ApiService } from '../../core/api.service';
import { Store } from '../../core/store';
import { Workspace } from '../../core/models';
import { PaperclipService } from '../../core/services/paperclip.service';
import { TeamBuilderService, TeamResult, TeamStep } from '../../core/services/team-builder.service';
import { PaperclipCompany } from '../../core/domain/integrations';
import { CredentialSecret } from '../../core/domain/credentials';
import {
  HARNESS_PRESETS, HarnessKind, LOCAL_MODEL, MCP_CATALOG, PROVIDER_LABELS, ProviderKind, TEAM_TEMPLATES, TeamRole, TeamTemplate,
  WorkspaceAccess,
} from '../../core/domain/team-templates';

const clone = <T>(v: T): T => JSON.parse(JSON.stringify(v));

@Component({
  selector: 'dw-team-builder',
  standalone: true,
  imports: [FormsModule],
  template: `
    <div class="panel">
      <div class="head">
        <div>
          <h3>Paperclip-Teams aus Vorlagen</h3>
          <p class="hint">Jede Rolle wird ein DockWeave-Agent (Standard: im herdr-Pane) mit eigenem <code>/memory</code>, Workspace-Zugriff, MCP-Servern und Modell, dazu ein Paperclip-Agent mit Rolle und Berichtslinie. Der Lead zerlegt Goals in Child-Issues für die anderen Rollen.</p>
        </div>
        <span class="spacer"></span>
        <label class="file small">Vorlage laden (JSON)<input type="file" accept="application/json" (change)="importTemplate($event)" /></label>
        <button class="small" (click)="exportTemplate()" [disabled]="!template()">Als JSON exportieren</button>
      </div>

      @if (error()) { <div class="notice error">{{ error() }}</div> }

      <div class="grid">
        <section class="templates">
          <h4>Vorlagen</h4>
          @for (t of templates(); track t.id) {
            <button class="tpl" [class.active]="template()?.id === t.id" (click)="select(t)">
              <span class="tpl-name">{{ t.name }}</span>
              <span class="muted">{{ t.roles.length }} Agenten · {{ t.orgUnit }}</span>
              <span class="tpl-desc">{{ t.description }}</span>
            </button>
          }
        </section>

        @if (template(); as t) {
          <section class="config">
            <div class="form">
              <label class="field">Teamname <input [(ngModel)]="teamName" name="teamName" /></label>
              <label class="field">Präfix der Agentennamen <input [(ngModel)]="prefix" name="prefix" (ngModelChange)="checkConflicts()" /></label>
              <label class="field">Paperclip-Company
                <select [(ngModel)]="companyId" name="company">
                  <option value="">Neue Company „{{ teamName || '…' }}“</option>
                  @for (c of companies(); track c.id) { <option [value]="c.id">{{ c.name }}</option> }
                </select>
              </label>
              <label class="field">Projekt (Workspace)
                <select [(ngModel)]="workspaceId" name="workspace">
                  <option value="">kein Projekt</option>
                  @for (w of workspaces(); track w.id) { <option [value]="w.id">{{ w.name }} · {{ w.host_path }}</option> }
                </select>
              </label>
              <label class="field">Heartbeat
                <select [(ngModel)]="heartbeat" name="heartbeat">
                  <option [ngValue]="0">aus (nur bei Zuweisung wecken)</option>
                  <option [ngValue]="10">alle 10 min</option>
                  <option [ngValue]="30">alle 30 min</option>
                  <option [ngValue]="60">stündlich</option>
                </select>
              </label>
              <label class="field">Sitzungsdauer Broker
                <select [(ngModel)]="ttl" name="ttl"><option value="8h">8 h</option><option value="24h">24 h (Maximum)</option></select>
              </label>
              <label class="field">DeepSeek-Zugang
                <select [(ngModel)]="deepseekCredential" name="ds">
                  @for (c of secretsFor('deepseek'); track c.name) { <option [value]="c.name">{{ c.name }}</option> }
                  @if (!secretsFor('deepseek').length) { <option value="deepseek-main">deepseek-main (fehlt im Vault)</option> }
                </select>
              </label>
              <label class="field">ChatGPT-Zugang (codex)
                <select [(ngModel)]="codexCredential" name="cx">
                  @for (c of secretsFor('codex-chatgpt'); track c.name) { <option [value]="c.name">{{ c.name }}</option> }
                  @if (!secretsFor('codex-chatgpt').length) { <option value="codex-main">codex-main (fehlt im Vault)</option> }
                </select>
              </label>
              <label class="field">Lokales Modell: URL (OpenAI-kompatibel, Decision-Modus)
                <input [(ngModel)]="localUrl" name="localUrl" placeholder="http://172.17.0.1:8085/v1" />
              </label>
              <label class="field">Lokales Modell: Name
                <input [(ngModel)]="localModelName" name="localModelName" placeholder="inkling-2-mini-agent" />
              </label>
              <label class="check"><input type="checkbox" [(ngModel)]="start" name="start" /> Agenten gleich starten</label>
            </div>

            <div class="bulk">
              <span class="muted">Alle opencode-Rollen auf:</span>
              <button class="small" (click)="setAllProviders('deepseek')">DeepSeek</button>
              <button class="small" (click)="setAllProviders('inkling')">Lokales Modell</button>
              <button class="small" (click)="setAllHarness('herdr')">alle über herdr</button>
              <button class="small" (click)="setAllHarness('docker')">alle ohne herdr</button>
              <span class="spacer"></span>
              <button class="small" (click)="addRole()" [disabled]="roles().length >= 12">+ Rolle</button>
            </div>

            <div class="roles">
              <div class="role head-row">
                <span>Agent / Paperclip</span><span>Harness</span><span>Modell</span><span>Workspace</span><span>MCP-Server</span><span></span>
              </div>
              @for (r of roles(); track $index; let i = $index) {
                <div class="role">
                  <span class="who">
                    <span class="mono">{{ prefix }}-{{ r.key }}</span>
                    <span class="muted">{{ r.name }} · {{ r.title }} · {{ r.paperclipRole }}@if (r.lead) { · <b>Lead</b> }</span>
                  </span>
                  <select [ngModel]="r.harness" (ngModelChange)="setHarness(i, $event)" [name]="'h' + i">
                    @for (h of harnessKinds; track h) { <option [value]="h">{{ harness[h].label }}</option> }
                  </select>
                  <select [ngModel]="r.provider" (ngModelChange)="patch(i, { provider: $event })" [name]="'p' + i" [disabled]="harness[r.harness].providers.length < 2" [title]="modelTitle(r)">
                    @for (p of harness[r.harness].providers; track p) { <option [value]="p">{{ modelLabel(r, p) }}</option> }
                  </select>
                  <select [ngModel]="r.workspace" (ngModelChange)="patch(i, { workspace: $event })" [name]="'w' + i">
                    <option value="rw">lesen + schreiben</option><option value="ro">nur lesen</option><option value="none">kein Zugriff</option>
                  </select>
                  <span class="chips">
                    @for (k of mcpKeys; track k) {
                      <button class="chip" [class.on]="r.mcp.includes(k)" (click)="toggleMcp(i, k)" [title]="mcp[k].description">{{ mcp[k].label }}</button>
                    }
                  </span>
                  <button class="small danger" (click)="removeRole(i)" [disabled]="r.lead || roles().length <= 1" title="Rolle entfernen">✕</button>
                </div>
                @if (harness[r.harness].note) { <div class="note muted">{{ prefix }}-{{ r.key }}: {{ harness[r.harness].note }}</div> }
              }
            </div>

            @if (conflicts().length) {
              <div class="notice error">Diese Agenten gibt es schon: {{ conflicts().join(', ') }}. Anderes Präfix wählen; bestehende Agenten werden nie verändert.</div>
            }
            <div class="actions">
              <button class="primary" (click)="create()" [disabled]="busy() || !canCreate()">Team anlegen ({{ roles().length }} Agenten)</button>
              @if (busy()) { <span class="muted">läuft … {{ steps().length }} Schritte</span> }
            </div>

            @if (steps().length) {
              <h4>Protokoll</h4>
              <div class="log">
                @for (s of steps(); track $index) {
                  <div class="step" [class]="s.state">
                    <span class="state">{{ s.state === 'ok' ? '✓' : s.state === 'warn' ? '!' : '✕' }}</span>
                    <span class="mono">{{ s.role }}</span><span>{{ s.step }}</span>
                    @if (s.detail) { <span class="muted detail">{{ s.detail }}</span> }
                  </div>
                }
              </div>
            }

            @if (result(); as res) {
              <h4>Mini-Test</h4>
              <p class="hint">Legt in Paperclip einen kleinen Task für einen Agenten an und weckt ihn. Das Ergebnis erscheint im Paperclip-Tab und im Terminal des Agenten. Beim ersten Start installieren opencode- und Claude-Agenten ihre Harness (1–3 Minuten); erst danach antworten sie.</p>
              <div class="actions">
                <select [(ngModel)]="testAgent" name="testAgent">
                  @for (a of res.agents; track a.dockweave) { @if (a.paperclipId) { <option [value]="a.paperclipId">{{ a.role }} ({{ a.dockweave }})</option> } }
                </select>
                <button class="small primary" (click)="miniTest(res)" [disabled]="busy() || !testAgent">Test-Task senden</button>
              </div>
              @if (testMessage()) { <div class="notice">{{ testMessage() }}</div> }
            }
          </section>
        } @else {
          <section class="config empty"><p class="muted">Links eine Vorlage wählen.</p></section>
        }
      </div>
    </div>
  `,
  styles: [`
    :host { display:block; height:100%; min-height:0; }
    .panel { padding:1rem 1.2rem; height:100%; box-sizing:border-box; overflow:auto; }
    .head { display:flex; align-items:flex-start; gap:.6rem; flex-wrap:wrap; margin-bottom:.6rem; }
    .head h3 { margin:0; font-size:1rem; color:#58a6ff; }
    .hint { color:#8b949e; font-size:.74rem; max-width:90ch; margin:.2rem 0 .4rem; }
    .grid { display:grid; grid-template-columns:minmax(240px, 300px) 1fr; gap:1rem; align-items:start; }
    @media (max-width:1000px) { .grid { grid-template-columns:1fr; } }
    section { background:#161b22; border:1px solid #30363d; border-radius:8px; padding:1rem; min-width:0; }
    h4 { margin:1rem 0 .4rem; font-size:.78rem; text-transform:uppercase; letter-spacing:.05em; color:#8b949e; }
    h4:first-child { margin-top:0; }
    .tpl { display:flex; flex-direction:column; gap:.15rem; width:100%; text-align:left; background:#0d1117; border:1px solid #30363d; border-radius:6px; padding:.55rem .65rem; margin-bottom:.45rem; color:#c9d1d9; cursor:pointer; }
    .tpl.active { border-color:#58a6ff; background:#11263b; }
    .tpl-name { font-weight:600; font-size:.82rem; }
    .tpl-desc { font-size:.72rem; color:#8b949e; }
    .form { display:grid; grid-template-columns:repeat(auto-fill, minmax(220px, 1fr)); gap:.4rem .8rem; }
    .field { display:flex; flex-direction:column; gap:.2rem; font-size:.72rem; color:#8b949e; }
    .check { display:flex; align-items:center; gap:.4rem; font-size:.76rem; color:#c9d1d9; }
    .bulk { display:flex; align-items:center; gap:.4rem; margin:.8rem 0 .4rem; flex-wrap:wrap; }
    .roles { border-top:1px solid #21262d; overflow-x:auto; }
    .role { display:grid; grid-template-columns:minmax(180px, 1.3fr) 150px 130px 130px minmax(220px, 2fr) 32px; gap:.4rem; align-items:center; padding:.4rem 0; border-bottom:1px solid #21262d; font-size:.76rem; min-width:860px; }
    .head-row { color:#8b949e; font-size:.68rem; text-transform:uppercase; letter-spacing:.04em; }
    .who { display:flex; flex-direction:column; gap:.1rem; min-width:0; }
    .chips { display:flex; flex-wrap:wrap; gap:.25rem; }
    .chip { font-size:.66rem; padding:.1rem .4rem; border-radius:10px; border:1px solid #30363d; background:transparent; color:#8b949e; cursor:pointer; }
    .chip.on { background:#1f6feb33; border-color:#1f6feb; color:#58a6ff; }
    .note { font-size:.68rem; padding:.1rem 0 .3rem; }
    .mono { font-family:ui-monospace, monospace; }
    .muted { color:#8b949e; font-size:.72rem; }
    .spacer { flex:1; }
    .actions { display:flex; gap:.5rem; align-items:center; margin:.7rem 0; flex-wrap:wrap; }
    .primary { background:#238636; border-color:#2ea043; color:#fff; }
    .danger { color:#f85149; }
    .small { padding:.15rem .45rem; font-size:.72rem; }
    .file { position:relative; overflow:hidden; border:1px solid #30363d; border-radius:6px; cursor:pointer; color:#c9d1d9; }
    .file input { position:absolute; inset:0; opacity:0; cursor:pointer; }
    .log { border-top:1px solid #21262d; max-height:320px; overflow:auto; }
    .step { display:flex; gap:.5rem; align-items:baseline; padding:.25rem 0; border-bottom:1px solid #21262d; font-size:.74rem; flex-wrap:wrap; }
    .step .state { width:1rem; text-align:center; font-weight:700; }
    .step.ok .state { color:#3fb950; } .step.warn .state { color:#d29922; } .step.error .state { color:#f85149; }
    .detail { overflow-wrap:anywhere; }
    .notice { padding:.5rem .7rem; background:#11263b; border:1px solid #1f6feb; border-radius:6px; margin:.4rem 0; font-size:.78rem; }
    .notice.error { background:#3d1114; border-color:#f85149; }
    code { font-size:.72rem; }
    .empty { min-height:200px; }
  `],
})
export class TeamBuilderComponent implements OnInit {
  private readonly api = inject(ApiService);
  private readonly paperclip = inject(PaperclipService);
  private readonly builder = inject(TeamBuilderService);
  private readonly store = inject(Store);

  readonly harness = HARNESS_PRESETS;
  readonly harnessKinds = Object.keys(HARNESS_PRESETS) as HarnessKind[];
  readonly providerLabels = PROVIDER_LABELS;
  readonly mcp = MCP_CATALOG;
  readonly mcpKeys = Object.keys(MCP_CATALOG);

  readonly templates = signal<TeamTemplate[]>(clone(TEAM_TEMPLATES));
  readonly template = signal<TeamTemplate | null>(null);
  readonly roles = signal<TeamRole[]>([]);
  readonly companies = signal<PaperclipCompany[]>([]);
  readonly workspaces = signal<Workspace[]>([]);
  readonly secrets = signal<CredentialSecret[]>([]);
  readonly conflicts = signal<string[]>([]);
  readonly steps = signal<TeamStep[]>([]);
  readonly result = signal<TeamResult | null>(null);
  readonly busy = signal(false);
  readonly error = signal('');
  readonly testMessage = signal('');
  private skillSources: Record<string, string> = {};

  teamName = '';
  prefix = '';
  companyId = '';
  workspaceId = '';
  heartbeat = 0;
  ttl = '24h';
  deepseekCredential = 'deepseek-main';
  codexCredential = 'codex-main';
  start = true;
  testAgent = '';
  localUrl = LOCAL_MODEL.baseUrl;
  localModelName = LOCAL_MODEL.model;

  readonly canCreate = computed(() => !!this.template() && this.roles().length > 0 && !this.conflicts().length);

  ngOnInit(): void {
    this.paperclip.config().subscribe({ next: c => this.skillSources = c.skill_sources ?? {}, error: () => {} });
    this.paperclip.status().subscribe({ next: s => this.companies.set(s.companies ?? []), error: e => this.error.set(`Paperclip: ${e.message}`) });
    this.api.workspaces().subscribe({ next: w => this.workspaces.set(w), error: () => {} });
    this.api.credentialSecrets().subscribe({
      next: s => {
        this.secrets.set(s);
        this.deepseekCredential = this.secretsFor('deepseek')[0]?.name ?? 'deepseek-main';
        this.codexCredential = this.secretsFor('codex-chatgpt')[0]?.name ?? 'codex-main';
      },
      error: () => {},
    });
  }

  secretsFor(provider: string): CredentialSecret[] {
    return this.secrets().filter(s => s.provider === provider);
  }

  modelLabel(r: TeamRole, p: ProviderKind): string {
    if (p === 'inkling') {
      if (r.localModel) return r.localModel.name;
      return `Lokales Modell · ${this.localModelName.trim() || LOCAL_MODEL.model}`;
    }
    if (r.provider === p && r.deepseekModel) {
      return `${this.providerLabels[p]} · ${r.deepseekModel}`;
    }
    return this.providerLabels[p];
  }

  modelTitle(r: TeamRole): string {
    if (!r.localModel) return '';
    return `${r.localModel.model} @ ${r.localModel.baseUrl}`;
  }

  select(t: TeamTemplate): void {
    this.template.set(t);
    this.roles.set(clone(t.roles));
    this.teamName = t.name.replace(/\s*\(.*\)\s*$/, '');
    this.prefix = t.id.split('-')[0].slice(0, 12);
    this.companyId = '';
    this.steps.set([]);
    this.result.set(null);
    this.testMessage.set('');
    this.checkConflicts();
  }

  checkConflicts(): void {
    const t = this.template();
    if (!t) return;
    this.conflicts.set(this.builder.conflicts(this.plan(t), this.store.agents()));
  }

  patch(i: number, p: Partial<TeamRole>): void {
    this.roles.update(rs => rs.map((r, j) => (j === i ? { ...r, ...p } : r)));
  }

  setHarness(i: number, h: HarnessKind): void {
    this.patch(i, { harness: h, provider: HARNESS_PRESETS[h].providers[0] });
  }

  setAllProviders(p: ProviderKind): void {
    this.roles.update(rs => rs.map(r => (HARNESS_PRESETS[r.harness].providers.includes(p) ? { ...r, provider: p } : r)));
  }

  /** Switch every role between its herdr and plain Docker variant (same harness type). */
  setAllHarness(runtime: 'herdr' | 'docker'): void {
    const pick = (r: TeamRole): HarnessKind => {
      const type = HARNESS_PRESETS[r.harness].type;
      const match = this.harnessKinds.find(h => HARNESS_PRESETS[h].type === type && HARNESS_PRESETS[h].runtime === runtime);
      return match ?? r.harness;
    };
    this.roles.update(rs => rs.map(r => {
      const h = pick(r);
      const providers = HARNESS_PRESETS[h].providers;
      return { ...r, harness: h, provider: providers.includes(r.provider) ? r.provider : providers[0] };
    }));
  }

  toggleMcp(i: number, key: string): void {
    const r = this.roles()[i];
    this.patch(i, { mcp: r.mcp.includes(key) ? r.mcp.filter(k => k !== key) : [...r.mcp, key] });
  }

  addRole(): void {
    const used = new Set(this.roles().map(r => r.key));
    let n = 1;
    while (used.has(`dev${n}`)) n++;
    this.roles.update(rs => [...rs, {
      key: `dev${n}`, name: `Developer ${n}`, title: 'Developer', paperclipRole: 'engineer', harness: 'opencode-herdr',
      provider: 'deepseek', workspace: 'rw' as WorkspaceAccess, mcp: ['context7'], capabilities: 'Setzt Child-Issues um, schreibt Tests.',
    }]);
    this.checkConflicts();
  }

  removeRole(i: number): void {
    this.roles.update(rs => rs.filter((_, j) => j !== i));
    this.checkConflicts();
  }

  private plan(t: TeamTemplate) {
    return {
      template: t, roles: this.roles(), prefix: this.prefix.trim(), companyId: this.companyId,
      teamName: this.teamName.trim() || t.name, workspace: this.workspaces().find(w => w.id === this.workspaceId) ?? null,
      start: this.start, heartbeatMinutes: Number(this.heartbeat) || 0, deepseekCredential: this.deepseekCredential,
      codexCredential: this.codexCredential, ttl: this.ttl, skillSources: this.skillSources,
      localModel: {
        baseUrl: this.localUrl.trim() || LOCAL_MODEL.baseUrl,
        model: this.localModelName.trim() || LOCAL_MODEL.model,
        name: this.localModelName.trim() === LOCAL_MODEL.model || !this.localModelName.trim() ? LOCAL_MODEL.name : this.localModelName.trim(),
      },
    };
  }

  async create(): Promise<void> {
    const t = this.template();
    if (!t) return;
    if (!/^[a-z][a-z0-9-]{0,15}$/.test(this.prefix.trim())) {
      this.error.set('Präfix: Kleinbuchstaben, Ziffern und -, beginnt mit einem Buchstaben, höchstens 16 Zeichen.');
      return;
    }
    await this.store.refresh();
    this.checkConflicts();
    if (this.conflicts().length) return;
    this.error.set('');
    this.busy.set(true);
    this.steps.set([]);
    this.result.set(null);
    try {
      const res = await this.builder.provision(this.plan(t), s => this.steps.update(list => [...list, s]));
      this.result.set(res);
      this.testAgent = res.agents.find(a => a.paperclipId)?.paperclipId ?? '';
      if (!this.companyId && res.companyId) {
        this.paperclip.status(res.companyId).subscribe({ next: s => this.companies.set(s.companies ?? []), error: () => {} });
      }
    } catch (e) {
      this.error.set(e instanceof Error ? e.message : String(e));
    } finally {
      this.busy.set(false);
      await this.store.refresh();
    }
  }

  async miniTest(res: TeamResult): Promise<void> {
    if (!this.testAgent || !res.companyId) return;
    this.busy.set(true);
    this.testMessage.set('');
    try {
      await firstValueFrom(this.paperclip.createIssue({
        company_id: res.companyId, title: 'Mini-Test: Antworte nur mit OK',
        description: 'Kurzer Funktionstest des Teams aus der DockWeave-Vorlage. Antworte nur mit OK und STATUS: DONE.',
        assignee_agent_id: this.testAgent,
      }));
      await firstValueFrom(this.paperclip.wake(this.testAgent, res.companyId));
      this.testMessage.set('Task angelegt und Agent geweckt. Ergebnis im Paperclip-Tab (Tasks) bzw. im Terminal des Agenten.');
    } catch (e) {
      this.testMessage.set(`Fehler: ${e instanceof Error ? e.message : String(e)}`);
    } finally {
      this.busy.set(false);
    }
  }

  exportTemplate(): void {
    const t = this.template();
    if (!t) return;
    const out: TeamTemplate = { ...t, id: `${t.id}-custom`, name: this.teamName || t.name, roles: this.roles() };
    const blob = new Blob([JSON.stringify(out, null, 2)], { type: 'application/json' });
    const a = document.createElement('a');
    a.href = URL.createObjectURL(blob);
    a.download = `${out.id}.team.json`;
    a.click();
    URL.revokeObjectURL(a.href);
  }

  importTemplate(ev: Event): void {
    const input = ev.target as HTMLInputElement;
    const file = input.files?.[0];
    input.value = '';
    if (!file) return;
    file.text().then(text => {
      const t = JSON.parse(text) as TeamTemplate;
      const problem = validateTemplate(t);
      if (problem) {
        this.error.set(`Vorlage ungültig: ${problem}`);
        return;
      }
      this.error.set('');
      this.templates.update(ts => [...ts.filter(x => x.id !== t.id), t]);
      this.select(t);
    }).catch(e => this.error.set(`Vorlage nicht lesbar: ${e.message ?? e}`));
  }
}

function validateTemplate(t: TeamTemplate): string {
  if (!t || typeof t.id !== 'string' || typeof t.name !== 'string' || !Array.isArray(t.roles) || !t.roles.length) {
    return 'id, name und roles fehlen';
  }
  if (t.roles.length > 12) return 'höchstens 12 Rollen';
  const keys = new Set<string>();
  for (const r of t.roles) {
    if (!/^[a-z][a-z0-9_-]{0,31}$/.test(r.key ?? '')) return `ungültiger key: ${r.key}`;
    if (keys.has(r.key)) return `doppelter key: ${r.key}`;
    keys.add(r.key);
    if (!(r.harness in HARNESS_PRESETS)) return `unbekannte Harness bei ${r.key}`;
    if (!HARNESS_PRESETS[r.harness].providers.includes(r.provider)) return `Modell passt nicht zur Harness bei ${r.key}`;
    if (!['rw', 'ro', 'none'].includes(r.workspace)) return `workspace bei ${r.key}`;
    if (!Array.isArray(r.mcp) || r.mcp.some(k => !(k in MCP_CATALOG))) return `unbekannter MCP-Server bei ${r.key}`;
    if (!r.name || !r.paperclipRole) return `name/paperclipRole fehlt bei ${r.key}`;
  }
  if (t.roles.filter(r => r.lead).length > 1) return 'höchstens ein Lead';
  return '';
}
