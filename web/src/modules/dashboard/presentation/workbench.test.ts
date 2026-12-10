import { describe, expect, expectTypeOf, it } from 'vitest';

import {
  EVIDENCE_STATE,
  PRESENTATION_STATUS,
  type PresentationItem,
  presentationStatusFromAlertLevel,
  presentationStatusFromHealthStatus,
  presentationStatusFromRequestAttentionKind,
  projectWorkbenchScenario,
  sortPresentationItems,
  type WorkbenchAction,
  type WorkbenchScenario,
} from './workbench';

const sampleScenario: WorkbenchScenario = {
  generatedAt: '2026-08-17T03:20:00.000Z',
  operational: { enabledModules: 22, failedTasks: 0, highRiskEvents: 0 },
  items: [
    {
      id: 'access-log-source',
      region: 'attention',
      status: PRESENTATION_STATUS.WARNING,
      evidenceState: EVIDENCE_STATE.SOURCE_FAILED,
      titleKey: 'access-log.title',
      descriptionKey: 'access-log.description',
      actionable: true,
      sourceMetadata: { loadStatus: 'error', displayState: 'critical', priority: 'critical' },
    },
    {
      id: 'outbound-network',
      region: 'attention',
      status: PRESENTATION_STATUS.UNKNOWN,
      evidenceState: EVIDENCE_STATE.MISSING,
      titleKey: 'outbound.title',
      descriptionKey: 'outbound.description',
      actionable: true,
      sourceMetadata: { loadStatus: 'normal', displayState: 'critical', priority: 'critical' },
    },
    {
      id: 'health-postgresql',
      region: 'health',
      status: PRESENTATION_STATUS.HEALTHY,
      evidenceState: EVIDENCE_STATE.CONFIRMED,
      titleKey: 'postgres.title',
      descriptionKey: 'postgres.description',
    },
  ],
  quickActions: [
    {
      id: 'build',
      iconKey: 'build',
      kind: 'action',
      titleKey: 'build.title',
      descriptionKey: 'build.description',
      route: '/build/jobs/create',
      showOnHome: true,
    },
    {
      id: 'audit',
      iconKey: 'audit-trail',
      kind: 'navigation',
      titleKey: 'audit.title',
      descriptionKey: 'audit.description',
      route: '/audit/logs',
      showOnHome: false,
    },
  ],
};

function item(id: string, status: PresentationItem['status'], occurredAt?: string): PresentationItem {
  return {
    id,
    region: status === PRESENTATION_STATUS.HEALTHY ? 'health' : 'attention',
    status,
    evidenceState: EVIDENCE_STATE.CONFIRMED,
    titleKey: id,
    descriptionKey: id,
    occurredAt,
  };
}

function presentationItem(overrides: Partial<PresentationItem> = {}): PresentationItem {
  return {
    id: 'fixture',
    region: 'attention',
    status: PRESENTATION_STATUS.WARNING,
    evidenceState: EVIDENCE_STATE.CONFIRMED,
    titleKey: 'fixture.title',
    descriptionKey: 'fixture.description',
    ...overrides,
  };
}

describe('dashboard workbench presentation model', () => {
  it('models navigation and retry actions as exclusive variants', () => {
    expectTypeOf({
      kind: 'navigate' as const,
      labelKey: 'details',
      route: '/details',
    }).toMatchTypeOf<WorkbenchAction>();
    expectTypeOf({ kind: 'retry' as const, labelKey: 'retry' }).toMatchTypeOf<WorkbenchAction>();
    expectTypeOf({ kind: 'navigate' as const, labelKey: 'details' }).not.toMatchTypeOf<WorkbenchAction>();
    expectTypeOf({ kind: 'retry' as const, labelKey: 'retry', route: '/details' }).not.toMatchTypeOf<WorkbenchAction>();
  });

  it('sorts by the five-state semantic order and keeps stable id ordering for ties', () => {
    const sorted = sortPresentationItems([
      item('healthy', PRESENTATION_STATUS.HEALTHY),
      item('info', PRESENTATION_STATUS.INFO),
      item('unknown', PRESENTATION_STATUS.UNKNOWN),
      item('warning-b', PRESENTATION_STATUS.WARNING, '2026-08-17T01:00:00Z'),
      item('error', PRESENTATION_STATUS.ERROR),
      item('warning-a', PRESENTATION_STATUS.WARNING, '2026-08-17T01:00:00Z'),
    ]);

    expect(sorted.map(({ id }) => id)).toEqual(['error', 'warning-a', 'warning-b', 'unknown', 'info', 'healthy']);
  });

  it('sorts equal-status timestamps by the represented instant instead of the ISO offset text', () => {
    const sorted = sortPresentationItems([
      presentationItem({ id: 'later', occurredAt: '2026-08-17T09:00:00+08:00' }),
      presentationItem({ id: 'earlier', occurredAt: '2026-08-17T00:30:00Z' }),
    ]);

    expect(sorted.map(({ id }) => id)).toEqual(['later', 'earlier']);
  });

  it('does not let legacy loader or display metadata override explicit presentation status', () => {
    const presentation = projectWorkbenchScenario(sampleScenario);
    const accessLog = presentation.attention.find(({ id }) => id === 'access-log-source');
    const outbound = presentation.attention.find(({ id }) => id === 'outbound-network');

    expect(accessLog).toMatchObject({
      status: PRESENTATION_STATUS.WARNING,
      evidenceState: EVIDENCE_STATE.SOURCE_FAILED,
      actionable: true,
      sourceMetadata: { loadStatus: 'error', displayState: 'critical', priority: 'critical' },
    });
    expect(outbound).toMatchObject({
      status: PRESENTATION_STATUS.UNKNOWN,
      evidenceState: EVIDENCE_STATE.MISSING,
      sourceMetadata: { displayState: 'critical', priority: 'critical' },
    });
  });

  it('keeps evidence state independent from severity and filters attention by explicit semantics', () => {
    const presentation = projectWorkbenchScenario(sampleScenario);

    expect(presentation.attention).toHaveLength(2);
    expect(presentation.attention.filter(({ status }) => status === PRESENTATION_STATUS.WARNING)).toHaveLength(1);
    expect(presentation.attention.filter(({ status }) => status === PRESENTATION_STATUS.UNKNOWN)).toHaveLength(1);
    expect(
      presentation.attention.filter(({ evidenceState }) => evidenceState === EVIDENCE_STATE.SOURCE_FAILED),
    ).toHaveLength(1);
    expect(presentation.attention.filter(({ evidenceState }) => evidenceState === EVIDENCE_STATE.MISSING)).toHaveLength(
      1,
    );
    expect(presentation.operational.needsReview).toBe(2);
    expect(presentation.operational.attentionStatusCounts.error).toBe(0);
  });

  it('rejects healthy or error claims without confirmed evidence', () => {
    const invalidScenario = {
      ...sampleScenario,
      items: [
        presentationItem({
          id: 'unconfirmed-healthy',
          region: 'health',
          status: PRESENTATION_STATUS.HEALTHY,
          evidenceState: EVIDENCE_STATE.MISSING,
        }),
      ],
    };

    expect(() => projectWorkbenchScenario(invalidScenario)).toThrow(/requires confirmed evidence/);
  });

  it('rejects unknown status when evidence claims a confirmed result', () => {
    const invalidScenario = {
      ...sampleScenario,
      items: [
        presentationItem({
          id: 'confirmed-unknown',
          status: PRESENTATION_STATUS.UNKNOWN,
          evidenceState: EVIDENCE_STATE.CONFIRMED,
        }),
      ],
    };

    expect(() => projectWorkbenchScenario(invalidScenario)).toThrow(/requires missing evidence/);
  });

  it('preserves an explicit error even when its loader completed normally', () => {
    const errorItem: PresentationItem = {
      id: 'confirmed-5xx',
      region: 'attention',
      status: PRESENTATION_STATUS.ERROR,
      evidenceState: EVIDENCE_STATE.CONFIRMED,
      titleKey: 'confirmed-5xx',
      descriptionKey: 'confirmed-5xx',
      sourceMetadata: { loadStatus: 'normal', displayState: 'normal', priority: 'normal' },
    };
    const presentation = projectWorkbenchScenario({
      generatedAt: '2026-08-17T03:20:00.000Z',
      operational: { enabledModules: 1, failedTasks: 0, highRiskEvents: 0 },
      items: [errorItem],
      quickActions: [],
    });

    expect(presentation.attention[0]?.status).toBe(PRESENTATION_STATUS.ERROR);
  });

  it('maps authoritative health and alert facts without collapsing distinct states', () => {
    expect(presentationStatusFromHealthStatus('healthy')).toBe(PRESENTATION_STATUS.HEALTHY);
    expect(presentationStatusFromHealthStatus('degraded')).toBe(PRESENTATION_STATUS.WARNING);
    expect(presentationStatusFromHealthStatus('unknown')).toBe(PRESENTATION_STATUS.UNKNOWN);
    expect(presentationStatusFromHealthStatus('disabled')).toBe(PRESENTATION_STATUS.INFO);
    expect(presentationStatusFromAlertLevel('error')).toBe(PRESENTATION_STATUS.ERROR);
    expect(presentationStatusFromAlertLevel('warning')).toBe(PRESENTATION_STATUS.WARNING);
    expect(presentationStatusFromAlertLevel('info')).toBe(PRESENTATION_STATUS.INFO);
    expect(presentationStatusFromRequestAttentionKind('server-error')).toBe(PRESENTATION_STATUS.ERROR);
    expect(presentationStatusFromRequestAttentionKind('client-error')).toBe(PRESENTATION_STATUS.WARNING);
    expect(presentationStatusFromRequestAttentionKind('slow-request')).toBe(PRESENTATION_STATUS.WARNING);
  });

  it('supplies stable empty defaults for optional extended regions', () => {
    const presentation = projectWorkbenchScenario({
      generatedAt: '2026-08-17T03:20:00.000Z',
      operational: { enabledModules: 2, failedTasks: 0, highRiskEvents: 0 },
      items: [],
      quickActions: [],
    });

    expect(presentation.moduleCoverage).toEqual({
      registeredModules: 2,
      enabledModules: 2,
      degradedModules: 0,
      normalContributionSources: 0,
      failedContributionSources: 0,
    });
    expect(presentation.metricGroups).toEqual([]);
    expect(presentation.contextLinkGroups).toEqual([]);
    expect(presentation.resourceSummary).toEqual({ state: 'hidden', topCpu: [], topMemory: [], anomalies: [] });
  });

  it('selects home quick actions from presentation intent without imposing a fixed item count', () => {
    const scenario = {
      ...sampleScenario,
      quickActions: sampleScenario.quickActions.map((action) => ({ ...action, showOnHome: true })),
    };

    expect(projectWorkbenchScenario(scenario).homeQuickActions).toHaveLength(scenario.quickActions.length);
  });
});
