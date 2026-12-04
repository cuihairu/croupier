/** The demo-game E2E fixture drift lock: the
 * scripts/e2e/fixtures/demo-game/
 * player-manage.pagespec.json must correspond
 * one-to-one with the playerManagePageSpec constant (the
 * export transform is in toSaveRequestBody). Re-export
 * the fixture after changing the template, or this case
 * goes red; the E2E side's publish/execute assertions
 * treat that JSON as the source of truth. */
import { readFileSync } from 'node:fs';
import { resolve } from 'node:path';
import { playerManagePageSpec } from '../playerManage';

/** The same transform as the one-shot export script: a PageSpec to the PUT /pages/:pageKey request body. */
function toSaveRequestBody(spec: typeof playerManagePageSpec): Record<string, unknown> {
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

test('demo-game e2e pagespec fixture matches playerManagePageSpec', () => {
  const fixturePath = resolve(
    __dirname,
    '../../../../../../scripts/e2e/fixtures/demo-game/player-manage.pagespec.json',
  );
  const committed = JSON.parse(readFileSync(fixturePath, 'utf-8')) as Record<string, unknown>;
  const expected = JSON.parse(JSON.stringify(toSaveRequestBody(playerManagePageSpec)));
  expect(committed).toEqual(expected);
});
