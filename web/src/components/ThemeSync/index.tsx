/**
 * Theme applier: syncs the currently active theme (light/dark) into the antd runtime config and the static methods.
 *
 * - useAntdConfigSetter pushes algorithm/token -- components inside the ConfigProvider tree
 *   (tables/forms/modals/buttons...) reskin immediately;
 * - ConfigProvider.config syncs the static methods (message/notification/Modal.confirm
 *   are outside the React tree and consume the global static config);
 * - setInitialState pushes the shell tokens from the layout runtime config -- ProLayout's
 *   sider/header/bgLayout are not governed by ConfigProvider (defaultSettings static light
 *   tokens); without pushing on user theme-preference switches the shell stays light (the axe
 *   color-contrast family).
 *
 * Mount point: app.tsx innerProvider -- inside the plugin-antd rootContainer's
 * ConfigProvider and outside the routes, so the login page (layout:false) is covered too.
 * The correct first-frame algorithm is backed by app.tsx's antd runtime export; only the "switch" is handled here.
 */
import React, { useEffect, useRef } from 'react';
import { ConfigProvider, type ThemeConfig } from 'antd';
import { useAntdConfigSetter, useModel } from '@umijs/max';
import { usePresetAndResolvedTheme } from '@/hooks/useThemePref';
import { getAntdThemeConfig } from '@/utils/antdThemeConfig';
import { layoutTokenFor } from '../../../config/defaultSettings';

export const ThemeSync: React.FC = () => {
  const { preset, resolved } = usePresetAndResolvedTheme();
  const setAntdConfig = useAntdConfigSetter();
  const { setInitialState } = useModel('@@initialState');
  // The umi template's setter is a fresh reference on every render (created inline inside AntdProvider, not memoized):
  // putting it straight into the effect deps loops "push config -> AntdProvider re-renders -> setter gets a new reference ->
  // the effect pushes again" infinitely; React throws Maximum update depth and unmounts the whole tree (in production
  // the whole site went blank; jest cannot catch it because the mock setter is always stable). The latest-ref holds the
  // newest setter, so the effect deps keep only the semantic value (theme set x light/dark).
  const setterRef = useRef(setAntdConfig);
  setterRef.current = setAntdConfig;
  const setStateRef = useRef(setInitialState);
  setStateRef.current = setInitialState;

  useEffect(() => {
    const theme: ThemeConfig = getAntdThemeConfig(preset, resolved);
    // Two-level shallow-deep token merge: existing tokens in config.ts (e.g. borderRadius) are not wiped
    setterRef.current((prev) => ({
      ...prev,
      theme: {
        ...prev.theme,
        ...theme,
        token: { ...prev.theme?.token, ...theme.token },
      },
    }));
    ConfigProvider.config({ theme });
    // ProLayout shell tokens (sider/header/bgLayout) are replaced wholesale with each theme set x light/dark;
    // the other settings fields (title etc.) are preserved
    setStateRef.current((prev) => ({
      ...prev,
      settings: {
        ...(prev?.settings ?? {}),
        ...layoutTokenFor(preset, resolved),
      },
    }));
  }, [preset, resolved]);

  return null;
};
