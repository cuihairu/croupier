/**
 * SUI-026: JSON editing for non-object-root requests (shared by generated pages and composite page blocks).
 *
 * Structured controls can only express an object root; when the contract schema declares an
 * array/scalar/null root (the degraded form of the SUI-011 request compatibility grading),
 * SchemaFormRenderer provides a JSON editing entry through this component: the same handle
 * contract as the object form (validate/getSubmitValues/submit), the same AJV validator, and the
 * same binding execution chain — the payload is submitted as is (arrays/scalars are not wrapped
 * in an object shell; SUI-017 round-trip semantics). The UI also states the concrete reason a
 * structured form cannot be rendered (root type) and the entry that is actually available (this editor).
 */
import React, {
  useCallback,
  useEffect,
  useImperativeHandle,
  useMemo,
  useRef,
  useState,
} from 'react';
import { Alert, Button, Input } from 'antd';
import { getIntl } from '@umijs/max';
import validator from '@rjsf/validator-ajv8';
import type { RJSFSchema } from '@rjsf/utils';
import { deriveFormDefaults } from '@/utils/json';
import { primarySchemaType } from '@/utils/schemaDialect';
import type { FormValues, JSONValue, JSONSchema, FormPresentationSpec } from '@/types/dashboard';
import type { SchemaFormRendererHandle } from './index';

interface JsonRootEditorProps {
  spec: FormPresentationSpec;
  initialValues?: FormValues;
  onFinish?: (values: FormValues) => Promise<boolean | void> | boolean | void;
  onValuesChange?: (changedValues: FormValues, allValues: FormValues) => void;
  readonly?: boolean;
  disabled?: boolean;
  hideSubmit?: boolean;
  /** Overrides the default root-type explanation copy (SUI-042 branch downgrade gives a more specific reason). */
  reasonOverride?: string;
}

/** Whether the schema node itself is object-shaped (so keywords such as type can be read). */
function isSchemaNode(
  value: JSONSchema | undefined | null,
): value is JSONSchema & Record<string, unknown> {
  return !!value && typeof value === 'object' && !Array.isArray(value);
}

/** SUI-026: a non-object root type is declared (array/scalar/null) → JSON editing form.
 * Schemas without a declared type do not enter this form (the object form path and the SUI-025 fallback stay unchanged). */
export function isJsonRootSpec(schema?: JSONSchema | null): boolean {
  if (!isSchemaNode(schema)) return false;
  const root = primarySchemaType(schema as { type?: string | string[] });
  return root !== undefined && root !== 'object';
}

/** Display name of the root type (the {type} parameter of the localized reason). */
export function jsonRootTypeName(schema: Record<string, unknown>): string {
  const root = primarySchemaType(schema as { type?: string | string[] });
  return root ?? 'unknown';
}

function fmt(id: string, defaultMessage: string, values?: Record<string, string | number>): string {
  return getIntl().formatMessage({ id, defaultMessage }, values);
}

const JsonRootEditor = React.forwardRef<SchemaFormRendererHandle, JsonRootEditorProps>(
  (
    {
      spec,
      initialValues,
      onFinish,
      onValuesChange,
      readonly = false,
      disabled = false,
      hideSubmit = false,
      reasonOverride,
    },
    ref,
  ) => {
    const schema = spec.jsonSchema;
    // Seed: explicit initialValues wins; otherwise the SUI-018 defaults layer (including the root
    // type skeleton, SUI-017: root array `[]`/items skeleton, scalar type placeholder). Callers
    // often use `|| {}` as a fallback (CompositeRenderer/ResourcePageRenderer sectionInputs and the
    // like) — an object fallback is never a legal seed for a non-object root, so it is ignored and
    // the schema-derived value is used instead.
    const seed = useMemo<JSONValue>(() => {
      if (
        initialValues !== undefined &&
        initialValues !== null &&
        !(typeof initialValues === 'object' && !Array.isArray(initialValues))
      ) {
        return initialValues as JSONValue;
      }
      return (deriveFormDefaults(schema as never) ?? null) as JSONValue;
      // eslint-disable-next-line react-hooks/exhaustive-deps -- the seed only changes with the initial values / schema content, see the key below
    }, [initialValues, spec]);
    const seedText = useMemo(() => JSON.stringify(seed, null, 2), [seed]);

    const [text, setText] = useState<string>(seedText);
    const [parseError, setParseError] = useState<string | null>(null);
    const [schemaErrors, setSchemaErrors] = useState<string[]>([]);
    // Last successfully parsed value (the source returned by getSubmitValues; the old value is kept when parsing fails)
    const parsedRef = useRef<JSONValue>(seed);
    const textRef = useRef<string>(seedText);
    textRef.current = text;

    // Reseed only when the initial values are reset externally (JSON changed) or the spec is swapped (same key semantics); own edit echoes are skipped
    const reseedKey = useMemo(
      () => `${JSON.stringify(seed)}|${JSON.stringify(schema ?? null)}`,
      [seed, schema],
    );
    const lastReseedRef = useRef<string | null>(null);
    useEffect(() => {
      if (lastReseedRef.current === reseedKey) return;
      lastReseedRef.current = reseedKey;
      setText(seedText);
      setParseError(null);
      setSchemaErrors([]);
      parsedRef.current = seed;
    }, [reseedKey, seedText, seed]);

    /** Parses the current text; returns null on failure and records the parse error. */
    const parseCurrent = useCallback((): JSONValue | null => {
      try {
        const parsed = JSON.parse(textRef.current) as JSONValue;
        setParseError(null);
        return parsed;
      } catch (err) {
        setParseError(
          fmt('component.schemaFormRenderer.jsonRoot.invalidJson', 'JSON 解析失败：{message}', {
            message: err instanceof Error ? err.message : String(err),
          }),
        );
        return null;
      }
    }, []);

    const validate = useCallback((): boolean => {
      const parsed = parseCurrent();
      if (parsed === null) return false;
      parsedRef.current = parsed;
      // Same validator as the object form (@rjsf/validator-ajv8, SUI-016 same-source-as-server policy)
      const result = validator.validateFormData(parsed, (schema ?? {}) as RJSFSchema);
      if (!result.errors.length) {
        setSchemaErrors([]);
        return true;
      }
      const intl = getIntl();
      const mismatchTitle = intl.formatMessage({
        id: 'component.schemaFormRenderer.jsonRoot.schemaMismatch',
        defaultMessage: '请求 JSON 不符合 schema',
      });
      setSchemaErrors([
        mismatchTitle,
        ...result.errors.map((error) => `${error.property || 'root'}: ${error.message}`),
      ]);
      return false;
    }, [parseCurrent, schema]);

    const getSubmitValues = useCallback((): FormValues => {
      // Deliberate crossover: FormValues is declared as Record for object roots; for a JSON root
      // the whole value is the request payload (array/scalar), JSONValue is kept as is at runtime,
      // and the server validates against the contract schema (SUI-016). This only happens in the
      // JSON root form.
      return parsedRef.current as FormValues;
    }, []);

    const submit = useCallback((): void => {
      if (!validate()) return;
      void onFinish?.(getSubmitValues());
    }, [validate, onFinish, getSubmitValues]);

    useImperativeHandle(
      ref,
      () => ({ submit, validate, getValues: getSubmitValues, getSubmitValues }),
      [submit, validate, getSubmitValues],
    );

    const handleChange = useCallback(
      (event: React.ChangeEvent<HTMLTextAreaElement>): void => {
        const next = event.target.value;
        setText(next);
        try {
          const parsed = JSON.parse(next) as JSONValue;
          parsedRef.current = parsed;
          setParseError(null);
          onValuesChange?.({}, parsed as FormValues);
        } catch {
          // Illegal JSON is allowed as an intermediate editing state: keep the old parsed value, do not interrupt input
        }
      },
      [onValuesChange],
    );

    const reason =
      reasonOverride ??
      fmt(
        'component.schemaFormRenderer.jsonRoot.reason',
        '该请求是 {type} 类型，结构化表单无法表达；请编辑完整请求 JSON——提交仍经本页面绑定的同一执行与 schema 校验链。',
        {
          type: isSchemaNode(schema) ? jsonRootTypeName(schema) : 'unknown',
        },
      );
    const title = fmt('component.schemaFormRenderer.jsonRoot.title', '请求 JSON');

    return (
      <div className="schema-form-json-root">
        <div className="schema-form-json-root__title">{title}</div>
        <Alert
          type="info"
          showIcon
          style={{ marginBottom: 12 }}
          title={reason}
          data-testid="json-root-reason"
        />
        <Input.TextArea
          value={text}
          onChange={handleChange}
          readOnly={readonly}
          disabled={disabled}
          rows={8}
          style={{ fontFamily: 'monospace' }}
          data-testid="json-root-editor"
        />
        {parseError && <Alert type="error" showIcon style={{ marginTop: 12 }} title={parseError} />}
        {schemaErrors.length > 0 && (
          <Alert
            type="error"
            showIcon
            style={{ marginTop: 12 }}
            title={schemaErrors[0]}
            description={
              <ul style={{ margin: 0, paddingLeft: 16 }}>
                {schemaErrors.slice(1).map((item, index) => (
                  <li key={index}>{item}</li>
                ))}
              </ul>
            }
          />
        )}
        {!hideSubmit && (
          <Button
            type="primary"
            style={{ marginTop: 12 }}
            disabled={disabled}
            onClick={submit}
            data-testid="json-root-submit"
          >
            {fmt('component.schemaFormRenderer.submitFallback', '提交')}
          </Button>
        )}
      </div>
    );
  },
);

JsonRootEditor.displayName = 'JsonRootEditor';

export default JsonRootEditor;
