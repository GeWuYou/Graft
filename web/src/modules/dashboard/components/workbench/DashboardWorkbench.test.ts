import { mount } from '@vue/test-utils';
import { describe, expect, it, vi } from 'vitest';
import { defineComponent, h, inject, type InjectionKey, nextTick, type PropType, provide, ref } from 'vue';

import { BUILD_ROUTE_PATH } from '@/modules/build/contract/paths';
import { CONTAINER_ROUTE_PATH } from '@/modules/container/contract/paths';
import { MONITOR_ROUTE_PATH } from '@/modules/monitor/contract/paths';
import { SCHEDULED_TASK_ROUTE_PATH } from '@/modules/scheduled-task/contract/paths';

import enUS from '../../locales/en-US.json';
import zhCN from '../../locales/zh-CN.json';
import {
  EVIDENCE_STATE,
  PRESENTATION_STATUS,
  type PresentationItem,
  projectWorkbenchScenario,
  type WorkbenchPresentation,
  type WorkbenchResourceHotspot,
} from '../../presentation/workbench';
import DashboardWorkbench from './DashboardWorkbench.vue';
import componentSource from './DashboardWorkbench.vue?raw';
import contextLinkSource from './WorkbenchContextLinkList.vue?raw';
import WorkbenchPresentationList from './WorkbenchPresentationList.vue';
import presentationListSource from './WorkbenchPresentationList.vue?raw';
import presentationRowSource from './WorkbenchPresentationRow.vue?raw';

vi.mock('@/locales', () => ({
  currentLocale: ref('en-US'),
  t: (key: string, params?: Record<string, unknown>) => {
    const labels: Record<string, string> = {
      'dashboard.workbench.expand.attention': `More attention (${params?.count ?? 0})`,
      'dashboard.workbench.expand.health': `More health (${params?.count ?? 0})`,
      'dashboard.workbench.expand.contextLinks': `More actions (${params?.count ?? 0})`,
    };
    return labels[key] ?? `translated:${key}`;
  },
}));

vi.mock('@/shared/components/page', () => ({
  PageHeader: defineComponent({
    name: 'PageHeaderStub',
    setup(_props, { slots }) {
      return () => h('header', [slots.default?.(), slots.actions?.()]);
    },
  }),
}));

vi.mock('@/shared/components/responsive/ResponsiveContent.vue', () => ({
  default: defineComponent({
    name: 'ResponsiveContentStub',
    setup(_props, { attrs, slots }) {
      return () => h('div', attrs, slots.default?.());
    },
  }),
}));

vi.mock('@/shared/components/responsive/ResponsiveDialog.vue', () => ({
  default: defineComponent({
    name: 'ResponsiveDialogStub',
    setup(_props, { slots }) {
      return () => h('aside', slots.default?.());
    },
  }),
}));

vi.mock('@/shared/icons/MenuIcon.vue', () => ({
  default: defineComponent({
    name: 'GraftMenuIconStub',
    setup() {
      return () => h('i');
    },
  }),
}));

type CollapseContext = {
  isOpen: (value: string) => boolean;
};

const COLLAPSE_CONTEXT: InjectionKey<CollapseContext> = Symbol('collapse-context');

const surfaceStub = defineComponent({
  name: 'SurfaceStub',
  inheritAttrs: false,
  setup(_props, { attrs, slots }) {
    return () => h('section', attrs, [slots.header?.(), slots.default?.(), slots.action?.(), slots.footer?.()]);
  },
});

const buttonStub = defineComponent({
  name: 'ButtonStub',
  inheritAttrs: false,
  emits: ['click'],
  setup(_props, { attrs, emit, slots }) {
    return () =>
      h('button', { ...attrs, onClick: (event: MouseEvent) => emit('click', event) }, [
        slots.icon?.(),
        slots.default?.(),
        slots.suffix?.(),
      ]);
  },
});

const alertStub = defineComponent({
  name: 'AlertStub',
  props: { message: { type: String, default: '' } },
  setup(props, { slots }) {
    return () => h('section', { class: 'alert-stub' }, [props.message, slots.operation?.()]);
  },
});

const collapseStub = defineComponent({
  name: 'CollapseStub',
  props: { modelValue: { type: Array as PropType<string[]>, default: () => [] } },
  setup(props, { slots }) {
    provide(COLLAPSE_CONTEXT, {
      isOpen: (value) => props.modelValue.includes(value),
    });
    return () => h('div', { class: 'collapse-stub' }, slots.default?.());
  },
});

const collapsePanelStub = defineComponent({
  name: 'CollapsePanelStub',
  props: {
    value: { type: String, required: true },
  },
  setup(props, { slots }) {
    const collapse = inject(COLLAPSE_CONTEXT);
    return () =>
      h('section', [
        h('div', { class: 't-collapse-panel__header' }, slots.header?.()),
        collapse?.isOpen(props.value)
          ? h('div', { class: 't-collapse-panel__body' }, [
              h('div', { class: 't-collapse-panel__content' }, slots.default?.()),
            ])
          : null,
      ]);
  },
});

const quickActionStub = defineComponent({
  name: 'WorkbenchQuickActionItem',
  props: { action: { type: Object, required: true } },
  emits: ['activate'],
  setup(props, { emit }) {
    return () =>
      h(
        'button',
        { class: 'quick-action-stub', onClick: () => emit('activate', props.action) },
        String((props.action as { id?: string }).id ?? ''),
      );
  },
});

const statusStub = defineComponent({
  name: 'WorkbenchStatusIndicator',
  setup(_props, { attrs }) {
    return () => h('span', { ...attrs, class: 'workbench-status-stub' });
  },
});

const inputStub = defineComponent({
  name: 'InputStub',
  props: { modelValue: { type: String, default: '' }, placeholder: { type: String, default: '' } },
  emits: ['update:modelValue'],
  setup(props, { emit }) {
    return () =>
      h('input', {
        value: props.modelValue,
        placeholder: props.placeholder,
        onInput: (event: Event) => emit('update:modelValue', (event.target as HTMLInputElement).value),
      });
  },
});

const SAMPLE_TIMESTAMP = '2026-08-17T03:20:00.000Z';

function makeHotspot(id: string, name: string, cpuPercent: number, memoryPercent: number): WorkbenchResourceHotspot {
  return {
    id,
    name,
    shortId: `${id}-01`,
    image: `graft/${id}:latest`,
    state: 'running',
    health: 'healthy',
    restartCount: 0,
    cpuPercent,
    memoryPercent,
    memoryUsageBytes: 674_309_120,
    memoryLimitBytes: 2_147_483_648,
    collectedAt: SAMPLE_TIMESTAMP,
  };
}

const emptyPresentation = projectWorkbenchScenario({
  generatedAt: SAMPLE_TIMESTAMP,
  operational: { enabledModules: 0, failedTasks: 0, highRiskEvents: 0 },
  items: [],
  quickActions: [],
});

const baseWorkbenchPresentation = projectWorkbenchScenario({
  generatedAt: SAMPLE_TIMESTAMP,
  operational: { enabledModules: 22, failedTasks: 0, highRiskEvents: 0 },
  items: [
    ...Array.from({ length: 3 }, (_, idx) => ({
      id: idx === 0 ? 'access-log-source' : `access-log-source-${idx}`,
      region: 'attention' as const,
      status: PRESENTATION_STATUS.WARNING,
      evidenceState: EVIDENCE_STATE.SOURCE_FAILED,
      titleKey: 'dashboard.workbench.sourceUnavailable.title',
      descriptionKey: 'dashboard.workbench.sourceUnavailable.description',
    })),
    ...Array.from({ length: 3 }, (_, idx) => ({
      id: idx === 0 ? 'outbound-network' : `outbound-network-${idx}`,
      region: 'attention' as const,
      status: PRESENTATION_STATUS.UNKNOWN,
      evidenceState: EVIDENCE_STATE.MISSING,
      titleKey: 'dashboard.workbench.sourceUnavailable.title',
      descriptionKey: 'dashboard.workbench.sourceUnavailable.description',
    })),
    ...Array.from({ length: 5 }, (_, idx) => ({
      id: idx === 0 ? 'health-postgresql' : `health-service-${idx}`,
      region: 'health' as const,
      status: PRESENTATION_STATUS.HEALTHY,
      evidenceState: EVIDENCE_STATE.CONFIRMED,
      titleKey: 'dashboard.workbench.health.title',
      descriptionKey: 'dashboard.workbench.health.description',
    })),
  ],
  moduleCoverage: {
    registeredModules: 24,
    enabledModules: 22,
    degradedModules: 1,
    normalContributionSources: 8,
    failedContributionSources: 1,
  },
  metricGroups: [
    {
      id: 'metric-group:scheduler:scheduler.task-attention',
      titleKey: 'dashboard.widget.schedulerTaskAttention.title',
      sourceWidgetId: 'scheduler.task-attention',
      metrics: [
        {
          key: 'running',
          labelKey: 'dashboard.widget.schedulerTaskAttention.running',
          value: '2',
          tone: 'info',
          route: SCHEDULED_TASK_ROUTE_PATH.LIST,
        },
      ],
    },
  ],
  resourceSummary: {
    state: 'loaded',
    route: MONITOR_ROUTE_PATH.OBSERVABILITY_OVERVIEW,
    overview: {
      abnormalContainers: 1,
      collectedAt: SAMPLE_TIMESTAMP,
      cpuTotalPercent: 14.6,
      memoryTotalLimitBytes: 8_589_934_592,
      memoryTotalPercent: 42.1,
      memoryTotalUsageBytes: 3_616_776_192,
      runningContainers: 8,
    },
    topCpu: [makeHotspot('api', 'graft-api', 8.2, 31.4)],
    topMemory: [makeHotspot('postgres', 'graft-postgres', 2.3, 48.6)],
    anomalies: [
      {
        ...makeHotspot('worker', 'graft-worker', 1.7, 12.8),
        route: CONTAINER_ROUTE_PATH.DETAIL.replace(':id', 'worker'),
        state: 'restarting',
        health: 'unhealthy',
        restartCount: 4,
        status: 'Restarting (4)',
        reasonCode: 'state.restarting',
        reasonLabel: null,
      },
    ],
  },
  quickActions: [
    {
      id: 'create-build',
      iconKey: 'build',
      kind: 'action',
      titleKey: 'dashboard.workbench.quickActions.title',
      descriptionKey: 'dashboard.workbench.quickActions.drawerTitle',
      route: BUILD_ROUTE_PATH.CREATE,
      showOnHome: true,
    },
  ],
});

const workbenchWithContextLinks: WorkbenchPresentation = {
  ...baseWorkbenchPresentation,
  contextLinkGroups: [
    {
      id: 'context-link-group:build:recent-jobs',
      titleKey: 'dashboard.workbench.quickActions.title',
      sourceWidgetId: 'build.recent-jobs',
      links: Array.from({ length: 8 }, (_, index) => ({
        key: index === 0 ? 'build-jobs' : `build-jobs-${index}`,
        labelKey: 'dashboard.actions.details',
        route: BUILD_ROUTE_PATH.JOBS,
        disabled: false,
      })),
    },
  ],
};

function mountWorkbench(overrides: Partial<InstanceType<typeof DashboardWorkbench>['$props']> = {}) {
  return mount(DashboardWorkbench, {
    props: {
      generatedAt: SAMPLE_TIMESTAMP,
      navigationLinks: [],
      presentation: workbenchWithContextLinks,
      ...overrides,
    },
    global: {
      stubs: {
        TAlert: alertStub,
        TButton: buttonStub,
        TCard: surfaceStub,
        TCollapse: collapseStub,
        TCollapsePanel: collapsePanelStub,
        TInput: inputStub,
        TList: surfaceStub,
        TListItem: surfaceStub,
        TSkeleton: surfaceStub,
        TStatistic: { props: ['value'], template: '<strong>{{ value }}</strong>' },
        TProgress: { props: ['percentage'], template: '<div :data-progress="percentage" />' },
        TTag: surfaceStub,
        WorkbenchQuickActionItem: quickActionStub,
        WorkbenchStatusIndicator: statusStub,
      },
    },
  });
}

function mountActivityList(items: PresentationItem[]) {
  return mount(WorkbenchPresentationList, {
    props: {
      expandKey: 'dashboard.workbench.expand.activity',
      items,
      variant: 'activity',
      visibleLimit: 1,
    },
    global: {
      stubs: {
        TButton: buttonStub,
        TCollapse: collapseStub,
        TCollapsePanel: collapsePanelStub,
        TList: surfaceStub,
        TListItem: surfaceStub,
        WorkbenchStatusIndicator: statusStub,
      },
    },
  });
}

function flattenKeys(value: unknown, prefix = ''): string[] {
  if (!value || typeof value !== 'object' || Array.isArray(value)) {
    return [prefix];
  }
  return Object.entries(value).flatMap(([key, child]) => flattenKeys(child, prefix ? `${prefix}.${key}` : key));
}

describe('DashboardWorkbench', () => {
  it('keeps the first screen in operational priority order and applies the summary budgets', () => {
    const wrapper = mountWorkbench();

    expect(
      wrapper.findAll('[data-first-screen-region]').map((node) => node.attributes('data-first-screen-region')),
    ).toEqual(['operational-status', 'attention', 'health', 'module-coverage']);
    expect(wrapper.findAll('[data-workbench-kpi]').map((node) => node.attributes('data-workbench-kpi'))).toEqual([
      'attention',
      'modules',
      'failed-tasks',
      'high-risk-events',
    ]);
    expect(wrapper.get('[data-workbench-kpi="attention"] strong').text()).toBe('6');
    expect(wrapper.get('[data-workbench-kpi="modules"] strong').text()).toBe('22');
    expect(wrapper.findAll('[data-attention-id]')).toHaveLength(5);
    expect(wrapper.findAll('[data-health-id]')).toHaveLength(3);
    expect(wrapper.findAll('[data-context-link-key]')).toHaveLength(6);
    expect(wrapper.find('[data-secondary-region="activity"]').exists()).toBe(false);

    const contextLink = wrapper.get('[data-context-link-key="build-jobs"]');
    expect(contextLink.element.tagName).toBe('BUTTON');
    expect(contextLink.attributes('role')).toBeUndefined();
    expect(contextLink.element.parentElement?.getAttribute('role')).toBe('listitem');
  });

  it('keeps first-screen and detail surfaces in one continuous two-column flow', () => {
    const wrapper = mountWorkbench();
    const layout = wrapper.get('.workbench-layout');
    const primaryColumn = layout.get('.workbench-layout__column--primary');
    const secondaryColumn = layout.get('.workbench-layout__column--secondary');
    const primarySurfaceOrder = primaryColumn
      .findAll('.workbench-surface')
      .map((node) => node.classes().find((className) => className.startsWith('workbench-surface--')));
    const secondarySurfaceOrder = secondaryColumn
      .findAll('.workbench-surface')
      .map((node) => node.classes().find((className) => className.startsWith('workbench-surface--')));

    expect(layout.findAll('.workbench-layout__column')).toHaveLength(2);
    expect(wrapper.findAll('.workbench-details')).toHaveLength(0);
    expect(primarySurfaceOrder.slice(0, 2)).toEqual(['workbench-surface--attention', 'workbench-surface--resources']);
    expect(secondarySurfaceOrder.slice(0, 2)).toEqual([
      'workbench-surface--health',
      'workbench-surface--module-coverage',
    ]);
  });

  it('reveals attention, health, and contextual overflow through keyboard-accessible collapse triggers', async () => {
    const wrapper = mountWorkbench();

    const attentionTrigger = wrapper.get('[data-collapse-trigger="attention-more"]');
    expect(attentionTrigger.element.tagName).toBe('BUTTON');
    expect(attentionTrigger.attributes('type')).toBe('button');
    expect(attentionTrigger.attributes('aria-expanded')).toBe('false');
    expect(attentionTrigger.attributes('aria-controls')).toBe('workbench-attention-more-content');

    await attentionTrigger.trigger('keydown', { key: 'Enter' });
    await nextTick();
    expect(attentionTrigger.attributes('aria-expanded')).toBe('true');
    expect(wrapper.findAll('[data-attention-id]')).toHaveLength(6);
    const attentionContent = wrapper.get('[data-collapse-content="attention-more"]');
    expect(attentionContent.classes()).toContain('workbench-collapse__content');
    expect(attentionContent.element.parentElement?.classList.contains('t-collapse-panel__content')).toBe(true);
    expect(attentionContent.get('.workbench-list').classes()).toContain('workbench-list');

    await attentionTrigger.trigger('keydown', { key: 'Enter' });
    await nextTick();
    expect(attentionTrigger.attributes('aria-expanded')).toBe('false');
    expect(wrapper.findAll('[data-attention-id]')).toHaveLength(5);

    const healthTrigger = wrapper.get('[data-collapse-trigger="health-more"]');
    await healthTrigger.trigger('keydown', { key: ' ' });
    await nextTick();
    expect(healthTrigger.attributes('aria-expanded')).toBe('true');
    expect(wrapper.findAll('[data-health-id]')).toHaveLength(5);
    expect(wrapper.get('[data-collapse-content="health-more"] .workbench-list').classes()).toContain('workbench-list');

    const contextTrigger = wrapper.get('.workbench-surface--context-links [data-collapse-trigger]');
    expect(contextTrigger.attributes('aria-expanded')).toBe('false');
    expect(contextTrigger.attributes('aria-controls')).toMatch(/^workbench-context-more-.+-content$/);
    await contextTrigger.trigger('keydown', { key: 'Enter' });
    await nextTick();
    expect(contextTrigger.attributes('aria-expanded')).toBe('true');
    expect(wrapper.findAll('[data-context-link-key]')).toHaveLength(8);
    const contextContent = wrapper.get('[data-collapse-content^="context-more:"]');
    expect(contextContent.classes()).toEqual(expect.arrayContaining(['context-links', 'workbench-collapse__content']));
    expect(contextContent.attributes('role')).toBe('list');
    expect(contextContent.element.parentElement?.classList.contains('t-collapse-panel__content')).toBe(true);
  });

  it('keeps contextual routes separate from quick-entry ranking events', async () => {
    const wrapper = mountWorkbench();

    await wrapper.get('[data-context-link-key="build-jobs"]').trigger('click');
    await wrapper.get('[data-metric-key="running"]').trigger('click');
    await wrapper.get('.quick-action-stub').trigger('click');
    await wrapper.get('.workbench-surface--resources .workbench-surface__heading button').trigger('click');

    const navigations = wrapper.emitted('navigate') ?? [];
    expect(navigations).toContainEqual(['/build/jobs', 'contextual-action']);
    expect(navigations).toContainEqual(['/platform/scheduled-tasks', 'contextual-action']);
    expect(navigations).toContainEqual(['/build/jobs/create', 'quick-entry']);
    expect(navigations.at(-1)?.[1]).toBe('contextual-action');
    expect(navigations.at(-1)?.[0]).not.toBe('/infrastructure/docker/containers/resources');
  });

  it('renders bounded resource metrics, labeled ranking bars, and a container drill-down', async () => {
    const wrapper = mountWorkbench();

    expect(wrapper.get('[data-resource-state="loaded"]').attributes('data-resource-state')).toBe('loaded');
    expect(wrapper.findAll('[data-resource-group]')).toHaveLength(3);
    expect(wrapper.find('[data-secondary-region="activity"]').exists()).toBe(false);
    expect(wrapper.text()).toContain('graft-api');
    expect(wrapper.text()).toContain('graft-postgres');
    expect(wrapper.text()).toContain('graft-worker');
    expect(wrapper.findAll('[data-resource-metric]')).toHaveLength(4);
    expect(wrapper.get('[data-resource-group="cpu"] [data-progress]').attributes('data-progress')).toBe('8.2');
    expect(wrapper.get('[data-resource-group="memory"] [data-progress]').attributes('data-progress')).toBe('48.6');
    await wrapper.get('[data-container-anomaly-id="worker"]').trigger('click');
    expect(wrapper.emitted('navigate')?.at(-1)).toEqual([
      '/infrastructure/docker/containers/worker',
      'contextual-action',
    ]);
  });

  it('preserves loading, error, and empty feedback boundaries', () => {
    const loading = mountWorkbench({ loading: true, ready: false, presentation: emptyPresentation });
    expect(loading.find('.dashboard-workbench__loading').exists()).toBe(true);
    expect(loading.find('[data-first-screen-region]').exists()).toBe(false);

    const failed = mountWorkbench({
      errorMessage: 'summary unavailable',
      ready: false,
      presentation: emptyPresentation,
    });
    expect(failed.text()).toContain('summary unavailable');

    const empty = mountWorkbench({ presentation: emptyPresentation });
    expect(empty.find('[data-first-screen-region="attention"]').text()).toContain(
      'translated:dashboard.workbench.attention.empty',
    );
    expect(empty.find('.workbench-surface--resources').exists()).toBe(false);
  });

  it('keeps warning/unknown semantics distinct from error and filters drawer navigation without capping at home actions', async () => {
    const wrapper = mountWorkbench({
      navigationLinks: [
        {
          id: 'build-jobs',
          module_key: 'build',
          title: 'Build Jobs',
          group: 'Build',
          icon: 'build',
          route_location: BUILD_ROUTE_PATH.JOBS,
          order: 1,
        },
        {
          id: 'access-logs',
          module_key: 'access-log',
          title: 'Access Logs',
          group: 'Observability',
          icon: 'access-log',
          route_location: '/logs/access',
          order: 2,
        },
        {
          id: 'application-logs',
          module_key: 'application-log',
          title: 'Application Logs',
          group: 'Observability',
          icon: 'application-log',
          route_location: '/logs/application',
          order: 3,
        },
        {
          id: 'audit-logs',
          module_key: 'audit',
          title: 'Audit Logs',
          group: 'Security',
          icon: 'audit-trail',
          route_location: '/audit/logs',
          order: 4,
        },
      ],
    });
    expect(wrapper.get('[data-attention-id="access-log-source"]').classes()).toContain('attention-row--warning');
    expect(wrapper.get('[data-attention-id="outbound-network"]').classes()).toContain('attention-row--unknown');
    expect(wrapper.find('.attention-row--error').exists()).toBe(false);
    expect(wrapper.find('.health-row--emphasized').exists()).toBe(false);

    await wrapper.get('input').setValue('logs');
    expect(wrapper.find('.quick-entry-drawer__frequent').exists()).toBe(false);
    expect(wrapper.findAll('.quick-entry-drawer__navigation-item')).toHaveLength(3);
    expect(wrapper.text()).toContain('Access Logs');
    expect(wrapper.text()).toContain('Application Logs');
    expect(wrapper.text()).toContain('Audit Logs');
    expect(wrapper.text()).not.toContain('Build Jobs');
  });

  it('keeps new locale keys in parity and uses only token-driven component styling', () => {
    expect(flattenKeys(enUS.dashboard.workbench).sort()).toEqual(flattenKeys(zhCN.dashboard.workbench).sort());
    expect(flattenKeys(enUS.dashboard.widget).sort()).toEqual(flattenKeys(zhCN.dashboard.widget).sort());
    expect(enUS.dashboard.widget.monitorSystemHealth.hostResources).toBe('Host Resources');
    expect(zhCN.dashboard.widget.auditRiskEvents.sensitiveOperations.title).toBe('敏感操作');
    expect(enUS.dashboard.widget.announcementTimeline.title).toBe('Latest Announcements');
    expect(zhCN.dashboard.widget.backupHealth.available.label).toBe('备份可用');
    expect(enUS.dashboard.widget.runtimeTargetSummary.unavailable).toBe('Unavailable Targets');
    const workbenchSources = [componentSource, contextLinkSource, presentationListSource, presentationRowSource].join(
      '\n',
    );
    expect(workbenchSources).not.toMatch(/#[\dA-Fa-f]{3,8}\b/);
    expect(componentSource).not.toContain('/infrastructure/docker/containers/resources');
    expect(workbenchSources).toContain('var(--td-');
    expect(componentSource).toContain('border-left-width: 3px;');
  });
});

describe('WorkbenchPresentationList', () => {
  it('preserves activity timestamps when overflow rows are expanded', async () => {
    const items: PresentationItem[] = [
      {
        id: 'activity-visible',
        region: 'activity',
        status: 'info',
        evidenceState: 'confirmed',
        titleKey: 'dashboard.activity.visible',
        descriptionKey: 'dashboard.activity.visibleDescription',
        occurredAt: '2026-08-17T03:20:00.000Z',
      },
      {
        id: 'activity-overflow',
        region: 'activity',
        status: 'info',
        evidenceState: 'confirmed',
        titleKey: 'dashboard.activity.overflow',
        descriptionKey: 'dashboard.activity.overflowDescription',
        occurredAt: '2026-08-17T04:20:00.000Z',
      },
    ];
    const wrapper = mountActivityList(items);

    expect(wrapper.findAll('time').map((node) => node.attributes('datetime'))).toEqual([items[0].occurredAt]);

    await wrapper.get('[data-collapse-trigger="activity-more"]').trigger('keydown', { key: 'Enter' });
    await nextTick();

    expect(wrapper.findAll('time').map((node) => node.attributes('datetime'))).toEqual(
      items.map((item) => item.occurredAt),
    );
  });
});
