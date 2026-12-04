/** The decompileToTree gap fill: decompile.test.ts covers
 * the trunk and the unrestorable warnings; this file
 * covers exactly the following read-back branches:
 * 1) visibleWhen missing its key -> the condition-dropped
 *    warning (the L101 `c.key ?? ''` fallback side);
 * 2) a cascadePolicy whitelist hit -> restored to the node
 *    props (the L177 ternary true side);
 * 3) events.action carrying params / a chain step carrying
 *    no params (L350 true side, L356 false side);
 * 4) a toolbar action with no modal target but a single-
 *    step param chain -> the button onClick (L506 true
 *    side, L507 false side).
 *
 * Residual accounting correction (proven in round 9):
 * the full/multi-suite coverage aggregate reports phantom
 * uncovered lines for decompile.ts (e.g.
 * 58-59/64-67/92/101/177/278-279/371/449/454) -- caused
 * by the v8 provider dropping blocks when merging across
 * suites: running only this file + decompile.test.ts
 * gives stmts 99.81% / br 95.63% (the sole residual
 * L447), while mixing in a second importer
 * (compileContract) drops br to 95.33% and adds phantom
 * already-covered lines such as 101/177. The real
 * residual is only L447 (owningList's walk falling back
 * to ?? nodes when no table is found): toolbarButtons is
 * collected while restoreTableNode walks the same tree,
 * so tableId is necessarily inside the tree --
 * constructively unreachable, not forced. Do not raise
 * new fill-test items for this file based on full-sweep
 * residuals again. */
import { decompileToTree, type SpecSectionLike } from '../compiler';

describe('decompileToTree 缺口分支', () => {
  it('visibleWhen 缺 key：无法映射 → 丢弃并告警，不产出 visibleWhen', () => {
    const spec: SpecSectionLike[] = [
      {
        key: 'player.list',
        functionId: 'player.list',
        view: 'table',
        // a legal kind/path but a missing key -> judged unrestorable
        visibleWhen: { kind: 'equals', path: '/data/total', value: '10' },
      },
    ];
    const [tree, warnings] = decompileToTree(spec);
    expect(tree).toHaveLength(1);
    expect(warnings.some((w) => w.includes('显示条件无法还原'))).toBe(true);
    expect(tree[0].props.visibleWhen).toBeUndefined();
  });

  it('cascadePolicy 白名单值 → 还原为节点 props（非白名单值丢弃）', () => {
    const spec: SpecSectionLike[] = [
      { key: 'a', functionId: 'a.list', view: 'table', cascadePolicy: 'keep' },
      { key: 'b', functionId: 'b.list', view: 'fields', cascadePolicy: 'nope' },
    ];
    const [tree] = decompileToTree(spec);
    expect(tree.find((n) => n.props.sectionKey === 'a')?.props.cascadePolicy).toBe('keep');
    expect(tree.find((n) => n.props.sectionKey === 'b')?.props.cascadePolicy).toBeUndefined();
  });

  it('events：action 带 params、chain 步骤不带 params → 原样还原', () => {
    const spec: SpecSectionLike[] = [
      {
        key: 'player.list',
        functionId: 'player.list',
        view: 'table',
        events: [
          {
            event: 'rowSelected',
            action: {
              kind: 'openModal',
              target: 'modal-g1',
              params: { playerId: 'uid' },
            },
            chain: [{ kind: 'showMessage', target: '' }],
          },
        ],
      },
      {
        key: 'mail.send',
        group: 'modal-g1',
        functionId: 'mail.send',
        view: 'form',
        display: 'dialog',
      },
    ];
    const [tree, warnings] = decompileToTree(spec);
    expect(warnings).toEqual([]);
    const table = tree.find((n) => n.type === 'fnTable')!;
    const modal = tree.find((n) => n.type === 'modal')!;
    expect(table.props.onRowSelected).toEqual({
      kind: 'openModal',
      target: modal.id,
      params: { playerId: 'uid' },
      chain: [{ kind: 'showMessage', target: '' }],
    });
  });

  it('toolbar 动作无弹窗目标：单步带参链 → 按钮 onClick 收敛为主动作（无 chain 字段）', () => {
    const spec: SpecSectionLike[] = [
      {
        key: 'player.list',
        functionId: 'player.list',
        view: 'table',
        toolbar: {
          actions: [
            {
              label: { 'zh-CN': '刷新列表' },
              chain: [{ kind: 'refreshNode', target: 'player.list', params: { scope: 'all' } }],
            },
          ],
        },
      },
    ];
    const [tree, warnings] = decompileToTree(spec);
    expect(warnings).toEqual([]);
    const table = tree.find((n) => n.type === 'fnTable')!;
    const button = tree.find((n) => n.type === 'button')!;
    expect(button).toBeDefined();
    expect(button.props.title).toBe('刷新列表');
    expect(button.props.onClick).toEqual({
      kind: 'refreshNode',
      target: table.id,
      params: { scope: 'all' },
    });
    expect(table.props.toolbar).toBeUndefined();
  });
});
