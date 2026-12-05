import type { Resource, Run, Version } from '../api/platform.generated'

export type Section = 'overview' | 'scenarios' | 'history'
export type RunStatus = Run['status']
export type ResourceWithVersions = Resource & { versions: Version[] }

export interface Catalog {
  agents: ResourceWithVersions[]
  scenarios: ResourceWithVersions[]
  evaluators: Version[]
}

export type RunSummary = Run & {
  scenarioName: string
  agent: string
  duration: number | null
}

export type VersionChoice = { id: string; label: string; modality?: string }

export function stringField(object: Record<string, unknown>, key: string) {
  return typeof object[key] === 'string' ? object[key] : undefined
}

export function versionChoices(resources: ResourceWithVersions[], includeArchived = false): VersionChoice[] {
  return resources.filter(resource => includeArchived || !resource.archived).flatMap(resource =>
    resource.versions.filter(version => version.status === 'published')
      .sort((a, b) => b.version_number - a.version_number).map(version => ({
      id: version.id,
      label: (stringField(version.definition, 'title') || resource.title) + ' · v' + version.version_number,
      modality: version.kind === 'agent'
        ? ({ 'http-json-v1': 'text', 'ws-pcm-v1': 'voice' } as Record<string, string>)[stringField(version.definition, 'adapter') ?? '']
        : stringField(version.definition, 'modality'),
    })))
}

export function evaluatorLabel(version: Version) {
  return (stringField(version.definition, 'title') || stringField(version.definition, 'evaluator_id') || version.id)
    + ' · v' + version.version_number
}

export function summarizeRuns(runs: Run[], catalog?: Catalog): RunSummary[] {
  const scenarios = new Map(catalog && versionChoices(catalog.scenarios, true).map(item => [item.id, item.label]))
  const agents = new Map(catalog && versionChoices(catalog.agents, true).map(item => [item.id, item.label]))
  return runs.map(run => {
    const elapsed = run.started_at && run.finished_at
      ? Date.parse(run.finished_at) - Date.parse(run.started_at)
      : NaN
    return {
      ...run,
      scenarioName: run.scenario_version_ids.map(id => scenarios.get(id) ?? id).join(', '),
      agent: agents.get(run.agent_version_id) ?? run.agent_version_id,
      duration: Number.isFinite(elapsed) ? Math.max(0, Math.round(elapsed / 1000)) : null,
    }
  }).sort((a, b) => Date.parse(b.created_at) - Date.parse(a.created_at))
}
