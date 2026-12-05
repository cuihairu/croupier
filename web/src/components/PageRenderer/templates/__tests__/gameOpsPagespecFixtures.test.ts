/** DGR-007 drift locks: the four new demo-game E2E pagespec fixtures under
 * scripts/e2e/fixtures/demo-game/ must correspond one-to-one with their TSX
 * constants (the export transform is toSaveRequestBody, same as the
 * player-manage lock). Re-export the fixtures after changing a template, or
 * these cases go red; the E2E side's publish/execute assertions treat the
 * JSON files as the source of truth. */
import { readFileSync } from 'node:fs';
import { resolve } from 'node:path';

import { activityConfigPageSpec } from '../activityConfig';
import { banManagementPageSpec } from '../banManagement';
import { mailCompensationPageSpec } from '../mailCompensation';
import { orderReviewPageSpec } from '../orderReview';
import type { PageSpec } from '@/types/dashboard';

/** The same transform as the one-shot export script: a PageSpec to the PUT /pages/:pageKey request body. */
function toSaveRequestBody(spec: PageSpec): Record<string, unknown> {
  return {
    type: spec.type,
    resourceKey: spec.resourceKey,
    title: spec.title,
    description: spec.description,
    category: spec.category,
    order: spec.order ?? 0,
    icon: spec.icon ?? '',
    resource: spec.resource,
    bindings: spec.bindings,
  };
}

function expectFixtureMatches(spec: PageSpec, fixtureName: string): void {
  const fixturePath = resolve(
    __dirname,
    '../../../../../../scripts/e2e/fixtures/demo-game',
    `${fixtureName}.pagespec.json`,
  );
  const committed = JSON.parse(readFileSync(fixturePath, 'utf-8')) as Record<string, unknown>;
  const expected = JSON.parse(JSON.stringify(toSaveRequestBody(spec))) as Record<string, unknown>;
  expect(committed).toEqual(expected);
}

test('mail-compensation pagespec fixture matches mailCompensationPageSpec', () => {
  expectFixtureMatches(mailCompensationPageSpec, 'mail-compensation');
});

test('ban-management pagespec fixture matches banManagementPageSpec', () => {
  expectFixtureMatches(banManagementPageSpec, 'ban-management');
});

test('order-review pagespec fixture matches orderReviewPageSpec', () => {
  expectFixtureMatches(orderReviewPageSpec, 'order-review');
});

test('activity-config pagespec fixture matches activityConfigPageSpec', () => {
  expectFixtureMatches(activityConfigPageSpec, 'activity-config');
});
