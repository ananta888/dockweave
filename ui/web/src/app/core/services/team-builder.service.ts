import { Injectable, inject } from '@angular/core';
import { firstValueFrom } from 'rxjs';
import { ApiService } from '../api.service';
import { PaperclipService } from './paperclip.service';
import { Agent, Workspace } from '../models';
import {
  HARNESS_PRESETS, MCP_CATALOG, TeamRole, TeamTemplate, roleInstructions, skillDir,
} from '../domain/team-templates';

export interface TeamPlan {
  template: TeamTemplate;
  /** Edited copy of the template roles. */
  roles: TeamRole[];
  /** DockWeave agent names: `${prefix}-${role.key}`. */
  prefix: string;
  /** Existing Paperclip company id, or '' for a new one named teamName. */
  companyId: string;
  teamName: string;
  workspace: Workspace | null;
  start: boolean;
  heartbeatMinutes: number;
  deepseekCredential: string;
  codexCredential: string;
  ttl: string;
  skillSources: Record<string, string>;
  /** Local OpenAI-compatible server with decision mode (default: Inkling of deployments/llama-decision). */
  localModel: { baseUrl: string; model: string; name: string };
}

export type StepState = 'ok' | 'warn' | 'error';

export interface TeamStep {
  role: string;
  step: string;
  state: StepState;
  detail?: string;
}

export interface TeamResult {
  companyId: string;
  agents: { role: string; dockweave: string; paperclipId?: string }[];
  steps: TeamStep[];
}

const errMsg = (e: unknown): string => (e instanceof Error ? e.message : String(e));

// Provisions a team from a template: DockWeave agents through the authorized
// /api proxy (agent, workspace grant, skills, MCP, provider, start), then the
// Paperclip company, the lead and the other process agents through the
// gateway. Every step is reported; a failed step never aborts the whole team.
@Injectable({ providedIn: 'root' })
export class TeamBuilderService {
  private readonly api = inject(ApiService);
  private readonly paperclip = inject(PaperclipService);

  agentName(prefix: string, role: TeamRole): string {
    return `${prefix}-${role.key}`;
  }

  /** Names that already exist; the team builder refuses to touch existing agents. */
  conflicts(plan: TeamPlan, existing: Agent[]): string[] {
    const names = new Set(existing.map(a => a.name));
    return plan.roles.map(r => this.agentName(plan.prefix, r)).filter(n => names.has(n));
  }

  async provision(plan: TeamPlan, log: (s: TeamStep) => void): Promise<TeamResult> {
    const steps: TeamStep[] = [];
    const report = (s: TeamStep) => { steps.push(s); log(s); };
    const created: { role: TeamRole; agent: Agent }[] = [];

    for (const role of plan.roles) {
      const agent = await this.provisionAgent(plan, role, report);
      if (agent) created.push({ role, agent });
    }

    const result: TeamResult = { companyId: plan.companyId, agents: [], steps };
    let companyId = plan.companyId;
    if (!companyId) {
      try {
        const c = await firstValueFrom(this.paperclip.createCompany(plan.teamName, plan.template.description));
        companyId = c.id;
        report({ role: 'Team', step: 'Paperclip-Company', state: 'ok', detail: plan.teamName });
      } catch (e) {
        report({ role: 'Team', step: 'Paperclip-Company', state: 'error', detail: errMsg(e) });
        result.agents = created.map(c => ({ role: c.role.name, dockweave: c.agent.name }));
        return result;
      }
    }
    result.companyId = companyId;

    const ordered = [...created].sort((a, b) => Number(!!b.role.lead) - Number(!!a.role.lead));
    let leadId = '';
    const roleIds: Record<string, string> = {};
    for (const { role, agent } of ordered) {
      const name = plan.companyId ? `${plan.prefix}-${role.name}` : role.name;
      try {
        const r = await firstValueFrom(this.paperclip.ensureTeamAgent({
          company_id: companyId, dockweave_agent: agent.name, name, role: role.paperclipRole,
          title: role.title, reports_to: role.lead ? '' : leadId, mode: role.lead ? 'orchestrate' : '',
          timeout_sec: role.timeoutSec ?? 300, heartbeat_minutes: plan.heartbeatMinutes,
          capabilities: role.capabilities, team_name: plan.teamName,
          host_workspace: plan.workspace?.host_path ?? '',
        }));
        const id = r.agent?.id ?? '';
        if (role.lead) leadId = id;
        else if (id) roleIds[role.key] = id;
        result.agents.push({ role: role.name, dockweave: agent.name, paperclipId: id });
        report({ role: role.name, step: 'Paperclip-Agent', state: 'ok', detail: `${name} (${r.action})` });
      } catch (e) {
        result.agents.push({ role: role.name, dockweave: agent.name });
        report({ role: role.name, step: 'Paperclip-Agent', state: 'error', detail: errMsg(e) });
      }
    }
    // The team's reviewer (first QA/security role) takes the Paperclip review stages.
    const reviewer = ordered.find(c => !c.role.lead && (c.role.paperclipRole === 'qa' || c.role.paperclipRole === 'security'));
    if (reviewer && roleIds[reviewer.role.key]) roleIds['_reviewer'] = roleIds[reviewer.role.key];
    if (Object.keys(roleIds).length) {
      try {
        await firstValueFrom(this.paperclip.setTeamRoles(companyId, roleIds));
        report({ role: 'Team', step: 'Rollen-Datei für den Lead', state: 'ok', detail: Object.keys(roleIds).filter(k => !k.startsWith('_')).join(', ') + (roleIds['_reviewer'] ? ' · Reviewer für Review-Stufen gesetzt' : '') });
      } catch (e) {
        report({ role: 'Team', step: 'Rollen-Datei für den Lead', state: 'error', detail: errMsg(e) });
      }
    }
    return result;
  }

  private async provisionAgent(plan: TeamPlan, role: TeamRole, report: (s: TeamStep) => void): Promise<Agent | null> {
    const preset = HARNESS_PRESETS[role.harness];
    const name = this.agentName(plan.prefix, role);
    const step = async (label: string, fn: () => Promise<string | void>, warnOnly = false): Promise<boolean> => {
      try {
        const detail = await fn();
        report({ role: role.name, step: label, state: 'ok', detail: detail || undefined });
        return true;
      } catch (e) {
        report({ role: role.name, step: label, state: warnOnly ? 'warn' : 'error', detail: errMsg(e) });
        return false;
      }
    };

    let agent: Agent | null = null;
    const ok = await step('Agent anlegen', async () => {
      agent = await firstValueFrom(this.api.createAgent({
        name, type: preset.type, image: preset.image, runtime: preset.runtime, command: preset.command,
        display_name: `${role.title} · ${plan.prefix}`, org_unit: plan.template.orgUnit, role: role.name,
      }));
      return `${name} · ${preset.label}`;
    });
    if (!ok || !agent) return null;
    const a: Agent = agent;

    if (plan.workspace && role.workspace !== 'none') {
      await step(`Workspace ${plan.workspace.name} (${role.workspace})`, async () => {
        await firstValueFrom(this.api.createGrant(plan.workspace!.id, a.name, role.workspace));
      });
    }

    await step('Rollen-Instruktionen (AGENTS.md)', async () => {
      const text = roleInstructions(role, { name: plan.teamName, roles: plan.roles });
      await firstValueFrom(this.api.setInstructions(a.id, text));
      return `${text.split('\n').length} Zeilen`;
    }, true);

    // Only the role's tools: new agents start with copies of the type defaults;
    // switch off every inherited entry the role does not use.
    await step('Geerbte MCP-Server/Skills abschalten', async () => {
      const wantedMcp = new Set(role.mcp);
      const wantedSkills = new Set([...(role.skills ?? []),
        ...role.mcp.map(k => MCP_CATALOG[k]?.skill).filter((x): x is string => !!x)]);
      const [ownMcp, ownSkills, typeMcp, typeSkills] = await Promise.all([
        firstValueFrom(this.api.listMCP(a.name)), firstValueFrom(this.api.listSkills(a.name)),
        firstValueFrom(this.api.listTypeMCP(preset.type)), firstValueFrom(this.api.listTypeSkills(preset.type)),
      ]);
      let off = 0;
      const ownMcpNames = new Set((ownMcp ?? []).map(m => m.name));
      for (const m of ownMcp ?? []) {
        if (!m.enabled || wantedMcp.has(m.name)) continue;
        await firstValueFrom(this.api.updateMCP(a.name, m.id, { ...m, enabled: false }));
        off++;
      }
      for (const m of typeMcp ?? []) {
        if (!m.enabled || wantedMcp.has(m.name) || ownMcpNames.has(m.name)) continue;
        await firstValueFrom(this.api.addMCP(a.name, {
          name: m.name, transport: m.transport, command: m.command, args: m.args, url: m.url, enabled: false,
        }));
        off++;
      }
      const ownSkillNames = new Set((ownSkills ?? []).map(sk => sk.name));
      for (const sk of ownSkills ?? []) {
        if (!sk.enabled || wantedSkills.has(sk.name)) continue;
        await firstValueFrom(this.api.updateSkill(a.name, sk.id, { ...sk, enabled: false }));
        off++;
      }
      for (const sk of typeSkills ?? []) {
        if (!sk.enabled || wantedSkills.has(sk.name) || ownSkillNames.has(sk.name)) continue;
        await firstValueFrom(this.api.addSkill(a.name, { name: sk.name, description: sk.description, enabled: false }));
        off++;
      }
      return `${off} abgeschaltet`;
    });

    const skills = new Set(role.mcp.map(k => MCP_CATALOG[k]?.skill).filter((s): s is string => !!s));
    for (const skill of skills) {
      const source = plan.skillSources[skill];
      await step(`Skill ${skill}`, async () => {
        if (!source) throw new Error('Skill-Ordner im Gateway nicht gefunden');
        await firstValueFrom(this.api.addSkill(a.name, { name: skill, source_path: source, enabled: true }));
      });
    }

    for (const key of role.mcp) {
      const m = MCP_CATALOG[key];
      if (!m) continue;
      await step(`MCP ${key}`, async () => {
        if (key === 'decision') {
          await firstValueFrom(this.api.addMCP(a.name, {
            name: 'decision', transport: 'stdio', command: 'node', enabled: true,
            args: [`${skillDir(preset.type, 'decision-mcp')}/decision-mcp.mjs`, '--url', plan.localModel.baseUrl.replace(/\/v1\/?$/, ''), '--model', plan.localModel.model],
          }));
          return;
        }
        await firstValueFrom(this.api.addMCP(a.name, m.transport === 'http'
          ? { name: key, transport: 'http', url: m.url, enabled: true }
          : { name: key, transport: 'stdio', command: m.command, args: m.args, enabled: true }));
      });
    }

    const opencode = preset.type === 'opencode';
    if (opencode && role.provider === 'deepseek') {
      await step('Modell: DeepSeek über den Broker', async () => {
        const r = await firstValueFrom(this.api.enableDeepSeek(a.id, { credential: plan.deepseekCredential, model: role.deepseekModel ?? 'deepseek-flash', ttl: plan.ttl }));
        return `Sitzung bis ${new Date(r.expires_at).toLocaleString()}`;
      });
    } else if ((opencode || preset.type === 'hermes') && role.provider === 'inkling') {
      const m = role.localModel ?? plan.localModel;
      await step(`Modell: ${m.name} (lokal)`, async () => {
        await firstValueFrom(this.api.enableLocalProvider(a.id, { base_url: m.baseUrl, model: m.model, name: m.name }));
        return `${m.model} @ ${m.baseUrl}`;
      });
    }

    if (plan.start) {
      await step('Starten', async () => { await firstValueFrom(this.api.startAgent(a.id)); });
    }
    // herdr writes the codex token into the running agent's memory.
    if (role.harness === 'codex-herdr') {
      await step('Modell: ChatGPT über den Broker (herdr)', async () => {
        const r = await firstValueFrom(this.api.herdrPrepare(a.id, { credential: plan.codexCredential, ttl: plan.ttl }));
        return `Sitzung bis ${new Date(r.expires_at).toLocaleString()}`;
      });
    }
    if (role.harness === 'claude') {
      report({ role: role.name, step: 'Anmeldung', state: 'warn', detail: 'claude login einmal im Terminal des Agenten' });
    }
    return a;
  }
}
