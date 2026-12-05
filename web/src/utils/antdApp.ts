import type { MessageInstance } from 'antd/es/message/interface';
import type { NotificationInstance } from 'antd/es/notification/interface';
import type useApp from 'antd/es/app/useApp';

// Holds AntD App API instances (message/notification/modal) acquired via App.useApp().
// This allows non-React modules (e.g. requestErrorConfig) to use context-aware APIs
// instead of static message/notification/modal functions to avoid AntD 5 warnings
// and get theme/token-aware rendering.

/** The full App API shape following the antd version (message/notification/modal) */
export type AppApi = ReturnType<typeof useApp>;

/** The modal instance type (confirm/info/success/error/warning, the App-context variant) */
export type ModalHookAPI = AppApi['modal'];

let appApi: AppApi | null = null;

export function setAppApi(api: AppApi) {
  appApi = api;
}

/**
 * Clears the registration when the <AntdApp> holding the instance unmounts. Only clears while still pointing at the same instance,
 * avoiding a mistaken clear of a later holder. Without the cleanup the page keeps a dead instance pointing at the unmounted holder:
 * calls like message.xxx on it are silently dropped by antd (docs/BUGS.md BUG-022).
 */
export function clearAppApi(api: AppApi) {
  if (appApi === api) {
    appApi = null;
  }
}

export function getMessage(): MessageInstance | undefined {
  return appApi?.message;
}

export function getNotification(): NotificationInstance | undefined {
  return appApi?.notification;
}

export function getModal(): ModalHookAPI | undefined {
  return appApi?.modal;
}
