import React from 'react';
import type { JSONSchema } from '@/types/dashboard';
import type { ComponentType, PageNode } from './model';
import type { FunctionDescriptor } from '@/services/api/functions';

/** Component definition (a cross of amis plugin × Appsmith widget):
 * scaffold=default props instantiated on drop; propSchema=property panel declaration (rendered via rjsf);
 * Preview=real component preview inside the canvas. */
export interface ComponentDef {
  type: ComponentType;
  name: string;
  icon: React.ReactNode;
  /** Component panel grouping: function components are generated from contracts; basic components are dragged in directly. */
  category: 'function' | 'basic';
  /** Allowed parent node types (empty = arbitrary non-container position). */
  allowedParents?: ComponentType[];
  /** Allowed child node types (configured for container types only). */
  allowedChildren?: ComponentType[];
  /** Property panel JSON Schema (field conventions: title/span; events use format:'action'). */
  propSchema: (ctx: PropSchemaCtx) => JSONSchema;
  /** Generates default props from the function contract (required for function components). */
  scaffold: (fn?: FunctionDescriptor) => Record<string, unknown>;
  /** Canvas preview component. */
  Preview: React.FC<PreviewProps>;
  /** Component event set (WinForms style: declared events show up automatically in the property panel "Actions" tab). */
  events?: Array<{ name: string; label: string }>;
}

export interface PropSchemaCtx {
  /** All nodes (for filtering the event target dropdown). */
  nodes: PageNode[];
  /** Function contract cache. */
  fnById: Map<string, FunctionDescriptor>;
  /** Function bound to the current node (function components). */
  fn: FunctionDescriptor | undefined;
  /** All functions in the current scope (rebind dropdown). */
  allFns: FunctionDescriptor[];
}

export interface PreviewProps {
  node: PageNode;
  fn?: FunctionDescriptor;
  /** Preview mode allows interaction (real execution). */
  interactive?: boolean;
}

const registry = new Map<ComponentType, ComponentDef>();

export function registerComponent(def: ComponentDef): void {
  if (registry.has(def.type)) {
    throw new Error(`component already registered: ${def.type}`);
  }
  registry.set(def.type, def);
}

export function getComponent(type: ComponentType): ComponentDef | undefined {
  return registry.get(type);
}

/** Instantiates node props from the contract scaffold (skeleton on drop, amis style). */
export function scaffoldProps(
  type: ComponentType,
  fn?: FunctionDescriptor,
): Record<string, unknown> {
  return getComponent(type)?.scaffold(fn) ?? {};
}

export function allComponents(): ComponentDef[] {
  return Array.from(registry.values());
}

/** Child constraint check: whether the parent type accepts this child type. */
export function acceptsChild(parent: PageNode, childType: ComponentType): boolean {
  const def = getComponent(parent.type);
  if (!def?.allowedChildren) return false;
  return def.allowedChildren.includes(childType);
}

/** Whether the node can be placed at root level (non-container children). */
export function allowedAtRoot(type: ComponentType): boolean {
  return type !== 'fnForm' || true; // V1: all components may sit at root level; the modal drop zone is handled by the canvas
}

export function resetRegistryForTest(): void {
  registry.clear();
}
