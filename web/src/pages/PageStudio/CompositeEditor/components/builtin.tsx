import React from 'react';
import { Input } from 'antd';
import { registerComponent } from '../registry';
import type { CompositeView } from '../types';
import { fnTable } from './FnTable';
import { fnForm } from './FnForm';
import { fnFields } from './FnFields';
import { staticFormDef } from './StaticForm';
import { button } from './Button';
import { modal } from './Modal';
import { container } from './Container';
import { tabs } from './Tabs';
import { text } from './Text';

/** The built-in component registration entry (explicit onboarding, no import side effects -- for the registry onboarding order see index.tsx).
 * The component definitions are split across nine files: ./FnTable ./FnForm ./FnFields ./StaticForm ./Button ./Modal
 * ./Container ./Tabs ./Text; the shared schema fragments live in ./shared. */
export function registerBuiltinComponents(): void {
  registerComponent(fnTable);
  registerComponent(fnForm);
  registerComponent(fnFields);
  registerComponent(staticFormDef);
  registerComponent(button);
  registerComponent(modal);
  registerComponent(container);
  registerComponent(tabs);
  registerComponent(text);
}

/** View shape -> component type (for annotating function entries in the component panel). */
export function viewTypeToComponent(view: CompositeView): 'fnTable' | 'fnFields' | 'fnForm' {
  if (view === 'table') return 'fnTable';
  if (view === 'fields') return 'fnFields';
  return 'fnForm';
}

/** The text-input placeholder (used inline by the text Preview, avoiding the antd Input controlled warning). */
export function TextPreviewInput({ value }: { value: string }) {
  return <Input size="small" value={value} readOnly />;
}
