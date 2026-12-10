import { describe, expect, it } from 'vitest';

import { developmentRouterList as developmentRoutes } from './development-routes.development';
import { developmentRouterList as releaseRoutes } from './development-routes.release';

describe('development-only routes', () => {
  it('registers remaining development previews only in the development route list', () => {
    expect(developmentRoutes.some(({ path }) => path === '/mock/dashboard-preview')).toBe(false);

    const updatePreviewShell = developmentRoutes.find(({ path }) => path === '/mock');
    const updatePreview = updatePreviewShell?.children?.find(({ path }) => path === 'platform/updates');

    expect(updatePreviewShell?.name).toBe('DevelopmentUpdatePreviewShell');
    expect(updatePreview?.name).toBe('DevelopmentUpdatePreview');
    expect(updatePreview?.meta).toMatchObject({ hidden: true });
    expect(releaseRoutes).toEqual([]);
  });
});
