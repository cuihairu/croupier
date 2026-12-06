/// Pagespec form-layer tests: presentation fold (labels / enums / defaults /
/// order / groups), the unsupported ledger (never silent), and schema-level
/// x-enum-options label folding.
library;

import 'package:croupier_mobile/features/pagespec/pagespec_form.dart';
import 'package:croupier_mobile/features/pagespec/pagespec_model.dart';
import 'package:croupier_mobile/features/functions/schema_form_model.dart';
import 'package:flutter_test/flutter_test.dart';

FormPresentationModel presentation(Map<String, Object?> json) =>
    FormPresentationModel.fromJson(json);

void main() {
  test('null presentation → 空 build', () {
    final build = buildPagespecForm(null);
    expect(build.isEmpty, isTrue);
    expect(build.unsupported, isEmpty);
    expect(build.sections, isEmpty);
  });

  test('null schema → rawEditor 可见降级（schema_form 内建）', () {
    final build = buildPagespecForm(presentation({'layout': 'vertical'}));
    expect(build.sections, hasLength(1));
    expect(build.merged.rawEditor, isTrue);
    expect(
      build.unsupported,
      isEmpty,
    ); // built-in degradation is already visible, no extra accounting needed
  });

  test(
    'fold：label→title / enumOptions→enum+x-enum-labels / default / required 合并',
    () {
      final build = buildPagespecForm(
        presentation({
          'jsonSchema': {
            'type': 'object',
            'properties': {
              'status': {'type': 'string', 'title': '原始'},
              'amount': {'type': 'number', 'title': '金额'},
            },
            'required': [],
          },
          'fields': [
            {
              'key': 'status',
              'label': {'zh-CN': '状态'},
              'enumOptions': [
                {
                  'value': 'on',
                  'label': {'zh-CN': '启用'},
                },
                {
                  'value': 'off',
                  'label': {'zh-CN': '停用'},
                },
              ],
              'defaultValue': 'on',
            },
            {'key': 'amount', 'required': true},
          ],
        }),
      );
      expect(build.unsupported, isEmpty);
      final schema = build.merged;
      final status = schema.fields.firstWhere((f) => f.name == 'status');
      final amount = schema.fields.firstWhere((f) => f.name == 'amount');
      expect(status.title, '状态');
      expect(status.kind, FieldKind.enumSegmented);
      expect(status.enumValues, ['on', 'off']);
      expect(status.enumLabelOf('off'), '停用');
      expect(status.defaultValue, 'on');
      expect(amount.required, isTrue);
      expect(amount.title, '金额');
    },
  );

  test('visible=false 移除字段且从 required 摘除；order 重排', () {
    final build = buildPagespecForm(
      presentation({
        'jsonSchema': {
          'type': 'object',
          'properties': {
            'a': {'type': 'string', 'title': 'A'},
            'b': {'type': 'string', 'title': 'B'},
          },
          'required': ['b'],
        },
        'fields': [
          {'key': 'a', 'order': 1},
          {'key': 'b', 'visible': false},
        ],
      }),
    );
    expect(build.merged.fields.map((f) => f.name).toList(), ['a']);
    expect(build.merged.fields.first.required, isFalse);
    expect(build.unsupported, isEmpty);
  });

  test('不支持的 widget：从表单移除并显式记账', () {
    final build = buildPagespecForm(
      presentation({
        'jsonSchema': {
          'type': 'object',
          'properties': {
            'pic': {'type': 'string', 'title': '图片'},
            'keep': {'type': 'string', 'title': '保留'},
          },
          'required': ['pic'],
        },
        'fields': [
          {'key': 'pic', 'widget': 'ImageUpload'},
        ],
      }),
    );
    expect(build.merged.fields.map((f) => f.name).toList(), ['keep']);
    expect(build.unsupported, hasLength(1));
    expect(build.unsupported.single, contains('ImageUpload'));
    expect(build.unsupported.single, contains('移动端未支持'));
  });

  test('降级型 widget / MultiSelect / visibleWhen / remoteOptions 均记账不静默', () {
    final build = buildPagespecForm(
      presentation({
        'jsonSchema': {
          'type': 'object',
          'properties': {
            'note': {'type': 'string', 'title': '备注'},
            'tags': {'type': 'string', 'title': '标签'},
            'cond': {'type': 'string', 'title': '条件'},
            'src': {'type': 'string', 'title': '远程'},
          },
        },
        'fields': [
          {'key': 'note', 'widget': 'TextArea'},
          {'key': 'tags', 'widget': 'MultiSelect'},
          {
            'key': 'cond',
            'visibleWhen': {
              'field': 'other',
              'in': ['x'],
            },
          },
          {
            'key': 'src',
            'remoteOptions': {'functionId': 'f.list'},
          },
        ],
      }),
    );
    expect(
      build.merged.fields,
      hasLength(4),
    ); // all fields are present, only the shape is degraded
    expect(build.unsupported, hasLength(4));
    expect(build.unsupported.any((n) => n.contains('多行输入')), isTrue);
    expect(build.unsupported.any((n) => n.contains('多选')), isTrue);
    expect(build.unsupported.any((n) => n.contains('visibleWhen')), isTrue);
    expect(build.unsupported.any((n) => n.contains('远程选项')), isTrue);
  });

  test('未知 widget 与 schema 外字段记账；表内字段保留默认形态', () {
    final build = buildPagespecForm(
      presentation({
        'jsonSchema': {
          'type': 'object',
          'properties': {
            'x': {'type': 'string', 'title': 'X'},
          },
        },
        'fields': [
          {'key': 'x', 'widget': 'MysteryWidget'},
          {
            'key': 'ghost',
            'label': {'zh-CN': '幽灵'},
          },
        ],
      }),
    );
    expect(build.unsupported, hasLength(2));
    expect(build.unsupported.any((n) => n.contains('MysteryWidget')), isTrue);
    expect(build.unsupported.any((n) => n.contains('ghost')), isTrue);
    expect(build.merged.fields.single.name, 'x');
  });

  test('groups 拆节：组内字段成节，未分组字段殿后', () {
    final build = buildPagespecForm(
      presentation({
        'jsonSchema': {
          'type': 'object',
          'properties': {
            'a': {'type': 'string', 'title': 'A'},
            'b': {'type': 'string', 'title': 'B'},
            'c': {'type': 'string', 'title': 'C'},
          },
        },
        'groups': [
          {
            'key': 'g1',
            'title': {'zh-CN': '第一组'},
            'fields': ['a', 'b'],
          },
        ],
      }),
    );
    expect(build.sections, hasLength(2));
    expect(build.sections[0].title, '第一组');
    expect(build.sections[0].spec.fields.map((f) => f.name), ['a', 'b']);
    expect(build.sections[1].title, isEmpty);
    expect(build.sections[1].spec.fields.map((f) => f.name), ['c']);
    // merged is complete across sections; the controller is built from it.
    expect(build.merged.fields, hasLength(3));
  });

  test('schema 级 x-enum-options 折叠为 x-enum-labels（recharge.channel 形态）', () {
    final build = buildPagespecForm(
      presentation({
        'jsonSchema': {
          'type': 'object',
          'properties': {
            'channel': {
              'type': 'string',
              'title': '支付渠道',
              'enum': ['official', 'ios'],
              'x-enum-options': [
                {
                  'value': 'official',
                  'label': {'zh-CN': '官方', 'en-US': 'Official'},
                },
                {
                  'value': 'ios',
                  'label': {'zh-CN': 'iOS', 'en-US': 'iOS'},
                },
                {
                  'value': 1,
                  'label': {'zh-CN': '非字符串值跳过'},
                },
                {'value': 'ghost'},
              ],
            },
          },
          'required': ['channel'],
        },
      }),
    );
    expect(build.unsupported, isEmpty);
    final channel = build.merged.fields.single;
    expect(channel.kind, FieldKind.enumSegmented);
    expect(channel.enumLabelOf('official'), '官方');
    expect(channel.enumLabelOf('ios'), 'iOS');
    // non-string value / unlabeled entries are skipped and fall back to the raw value.
    expect(channel.enumLabelOf('ghost'), 'ghost');
  });

  test('demo-game playerManage createForm：纯 schema 渲染必填校验字段', () {
    // the widget tests cover the full path; this confirms fold produces no degradation accounting.
    final build = buildPagespecForm(
      presentation({
        'jsonSchema': {
          'type': 'object',
          'properties': {
            'nickname': {'type': 'string', 'title': '昵称'},
            'level': {'type': 'integer', 'title': '等级'},
            'vip': {'type': 'integer', 'title': 'VIP 等级'},
          },
          'required': ['nickname'],
        },
        'layout': 'vertical',
      }),
    );
    expect(build.unsupported, isEmpty);
    expect(build.merged.fields.map((f) => f.name), [
      'nickname',
      'level',
      'vip',
    ]);
    expect(build.merged.fields.first.required, isTrue);
    expect(build.merged.fields[1].kind, FieldKind.integer);
  });
}
