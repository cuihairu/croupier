import React, { useEffect, useMemo, useState, useCallback } from 'react';
import { AppstoreOutlined, ThunderboltOutlined } from '@ant-design/icons';
import { Button, Drawer, Empty, Select, Spin } from 'antd';
import { FormattedMessage, useIntl } from '@umijs/max';
import classNames from 'classnames';
import GameIcon, { GAME_ICON_SIZE } from '@/components/GameIcon';
import { listMyGames, type Game, type GameEnvMeta } from '@/services/api';
import { persistMyScope } from '@/services/api/me';
import { getScope, markScopeReady, setScope } from '@/stores/scope';
import styles from './index.less';

type GameSelectorProps = {
  value?: string;
  envValue?: string;
  onChange?: (gameId?: string) => void;
  onEnvChange?: (env?: string) => void;
  className?: string;
  variant?: 'header' | 'inline' | 'mobile';
};

type EnvOption = {
  value: string;
  label: string;
  color?: string;
  description?: string;
};

const DEFAULT_ENV_OPTIONS: EnvOption[] = [
  { value: 'prod', label: 'PROD', color: '#13c2c2', description: 'Production' },
  { value: 'stage', label: 'STAGE', color: '#fa8c16', description: 'Staging' },
  { value: 'test', label: 'TEST', color: '#722ed1', description: 'Testing' },
  { value: 'dev', label: 'DEV', color: '#1677ff', description: 'Development' },
];

const FALLBACK_COLOR = '#8c8c8c';

const buildEnvOptions = (game?: Game): EnvOption[] => {
  if (!game) return [];
  const fromMeta =
    Array.isArray(game.envMeta) && game.envMeta.length > 0
      ? game.envMeta
      : Array.isArray(game.envs) && game.envs.length > 0
        ? game.envs.map((env) => ({ env }))
        : null;

  const source = (fromMeta ?? []) as (GameEnvMeta | EnvOption)[];
  return source
    .map((env) => {
      const name = (env as GameEnvMeta).env || (env as EnvOption).value;
      if (!name) return undefined;
      const fallback = DEFAULT_ENV_OPTIONS.find((opt) => opt.value === name);
      return {
        value: name,
        label: name.toUpperCase(),
        color: (env as GameEnvMeta).color || (env as EnvOption).color || fallback?.color,
        description:
          (env as GameEnvMeta).description ||
          (env as EnvOption).description ||
          fallback?.description,
      } as EnvOption;
    })
    .filter((env): env is EnvOption => Boolean(env?.value));
};

const GameSelector: React.FC<GameSelectorProps> = ({
  value,
  envValue,
  onChange,
  onEnvChange,
  className,
  variant = 'inline',
}) => {
  const canListGames =
    typeof window !== 'undefined' && Boolean(localStorage.getItem('token') || '');
  const intl = useIntl();

  const [games, setGames] = useState<Game[]>([]);
  const [loading, setLoading] = useState(false);
  const [initialLoadFinished, setInitialLoadFinished] = useState(!canListGames);
  const [drawerOpen, setDrawerOpen] = useState(false);

  const reloadGames = useCallback(async () => {
    if (!canListGames) {
      setInitialLoadFinished(true);
      return;
    }
    setLoading(true);
    try {
      const res = await listMyGames();
      const scopedGames = Array.isArray(res?.games) ? res.games : [];
      setGames(scopedGames);
      if (scopedGames.length === 0) {
        // No games assigned — unblock pages; requests go without scope
        // headers and the backend resolves its default scope.
        markScopeReady();
      }
    } catch (err) {
      console.error('Failed to load games', err);
      setGames([]);
      // Do not let a stale local scope be sent after the authoritative list
      // could not be loaded. Scoped requests will then show scope_required.
      setScope({ gameId: undefined, env: undefined }, { persist: true, emit: true });
    } finally {
      setLoading(false);
      setInitialLoadFinished(true);
    }
  }, [canListGames]);

  const isGameControlled = typeof value !== 'undefined';
  const [gameState, setGameState] = useState<string | undefined>(
    () => value ?? getScope().gameId ?? undefined,
  );

  const isEnvControlled = typeof envValue !== 'undefined';
  const [envState, setEnvState] = useState<string | undefined>(
    () => envValue ?? getScope().env ?? undefined,
  );

  useEffect(() => {
    if (isGameControlled) {
      setGameState(value);
    }
  }, [isGameControlled, value]);

  useEffect(() => {
    if (isEnvControlled) {
      setEnvState(envValue);
    }
  }, [envValue, isEnvControlled]);

  useEffect(() => {
    reloadGames();
  }, [reloadGames]);

  useEffect(() => {
    if (typeof window === 'undefined') return undefined;
    const onGamesChanged = () => {
      reloadGames();
    };
    window.addEventListener('games:changed', onGamesChanged);
    return () => {
      window.removeEventListener('games:changed', onGamesChanged);
    };
  }, [reloadGames]);

  const activeGame = useMemo(() => {
    if (!games.length) return undefined;
    const match = games.find((g) => g.name === gameState);
    return match || games[0];
  }, [games, gameState]);

  const envOptions = useMemo(() => buildEnvOptions(activeGame), [activeGame]);

  useEffect(() => {
    if (!games.length) {
      return;
    }
    if (!gameState || !games.some((g) => g.name === gameState)) {
      const fallback = games[0]?.name;
      if (fallback) {
        const fallbackEnv = buildEnvOptions(games[0])[0]?.value;
        if (!isGameControlled) {
          setGameState(fallback);
          setScope({ gameId: fallback, env: fallbackEnv }, { persist: true, emit: true });
        }
        onChange?.(fallback);
      }
    }
    // Do NOT mark scope ready here — env has not been validated against
    // the game's real env list yet. markScopeReady fires in the env
    // effect below, after both gameId and env are settled.
  }, [games, gameState, isGameControlled, onChange]);

  useEffect(() => {
    if (initialLoadFinished && games.length === 0) {
      setScope({ gameId: undefined, env: undefined }, { persist: true, emit: true });
      markScopeReady();
    }
  }, [games.length, initialLoadFinished]);

  useEffect(() => {
    if (!envOptions.length) {
      if (initialLoadFinished && activeGame) {
        setScope({ gameId: undefined, env: undefined }, { persist: true, emit: true });
        markScopeReady();
      }
      return;
    }
    const currentEnv = isEnvControlled ? envValue : envState;
    if (!currentEnv || !envOptions.some((env) => env.value === currentEnv)) {
      const fallback = envOptions[0]?.value;
      if (fallback) {
        if (!isEnvControlled) {
          setEnvState(fallback);
          setScope({ env: fallback }, { persist: true, emit: true });
        }
        onEnvChange?.(fallback);
      }
    }
    // gameId and env are both validated against the game's real env
    // list — pages can safely make API calls now.
    markScopeReady();
  }, [
    activeGame,
    envOptions,
    envState,
    envValue,
    initialLoadFinished,
    isEnvControlled,
    onEnvChange,
  ]);

  const handleGameChange = (next?: string) => {
    if (!next) {
      return;
    }
    if (!isGameControlled) {
      setGameState(next);
    }
    // When switching games, reset env to first available for the new game.
    // envOptions recomputes when gameState changes, but we need the value now.
    const targetGame = games.find((g) => g.name === next);
    const targetEnvs = buildEnvOptions(targetGame);
    const newEnv = targetEnvs[0]?.value;
    if (!isEnvControlled && newEnv) {
      setEnvState(newEnv);
    }
    const scopeUpdate = { gameId: next, env: newEnv };
    setScope(scopeUpdate, { persist: true, emit: true });
    onChange?.(next);
    if (newEnv) persistMyScope(next, newEnv).catch(() => {});
  };

  const handleEnvChange = (next?: string) => {
    if (!next) {
      return;
    }
    if (!isEnvControlled) {
      setEnvState(next);
    }
    setScope({ env: next }, { persist: true, emit: true });
    onEnvChange?.(next);
    const scope = getScope();
    if (scope.gameId && next) persistMyScope(scope.gameId, next).catch(() => {});
  };

  const currentEnv = (isEnvControlled ? envValue : envState) ?? envOptions[0]?.value;
  const colorDot = (color?: string) => ({
    backgroundColor: color || FALLBACK_COLOR,
  });

  const selectOptions = (games || []).map((game) => {
    const alias = game.aliasName || game.displayName || game.name;
    return {
      value: game.name,
      label: (
        <div className={styles.gameOption}>
          {/* Game icon: the profile icon first, falling back to a dice placeholder when empty/failed to load (handled inside GameIcon) */}
          <GameIcon icon={game.icon} name={alias} size={GAME_ICON_SIZE.sm} />
          <div className={styles.gameTexts}>
            <span className={styles.gameAlias}>{alias}</span>
            <span className={styles.gameId}>{game.name}</span>
          </div>
        </div>
      ),
      searchValue: `${game.name} ${alias}`.toLowerCase(),
    };
  });

  const envSelectOptions = envOptions.map((env) => ({
    value: env.value,
    label: (
      <div className={styles.gameOption}>
        <span className={styles.colorDot} style={colorDot(env.color)} />
        {/* The description comes from the contract (GameEnvMeta.description, falling back to built-in copy): GUX-004
            has env options show the semantic note the contract provides; without a description only the color dot + name render */}
        <span className={styles.gameTexts}>
          <span className={styles.gameAlias}>{env.label}</span>
          {env.description ? <span className={styles.envDesc}>{env.description}</span> : null}
        </span>
      </div>
    ),
    searchValue: `${env.value} ${env.label}`.toLowerCase(),
  }));

  const activeAlias =
    activeGame?.aliasName ||
    activeGame?.displayName ||
    activeGame?.name ||
    intl.formatMessage({
      id: 'component.gameSelector.activeAliasFallback',
      defaultMessage: '未选择游戏',
    });
  const activeEnvLabel =
    envOptions.find((item) => item.value === currentEnv)?.label ||
    currentEnv?.toUpperCase() ||
    'ENV';

  const selectorPanel = (
    <div
      className={classNames(styles.scopeInline, className, {
        [styles.compact]: variant === 'header',
        [styles.mobilePanel]: variant === 'mobile',
      })}
    >
      <div className={styles.inlineGroup}>
        <span className={styles.inlineLabel}>
          <AppstoreOutlined className={styles.inlineLabelIcon} />
          <FormattedMessage id="component.gameSelector.gameLabel" defaultMessage="游戏" />
        </span>
        {loading ? (
          <span className={styles.spinner}>
            <Spin size="small" />{' '}
            <FormattedMessage id="component.gameSelector.loading" defaultMessage="加载中" />
          </span>
        ) : games.length === 0 ? (
          <Empty
            image={Empty.PRESENTED_IMAGE_SIMPLE}
            description={intl.formatMessage({
              id: 'component.gameSelector.noGames',
              defaultMessage: '暂无游戏',
            })}
            style={{ margin: 0 }}
          />
        ) : (
          <Select
            data-testid="game-selector"
            aria-label={intl.formatMessage({
              id: 'component.gameSelector.gameLabel',
              defaultMessage: '游戏',
            })}
            className={styles.gameSelect}
            value={gameState}
            placeholder={intl.formatMessage({
              id: 'component.gameSelector.gamePlaceholder',
              defaultMessage: '选择游戏',
            })}
            onChange={(val) => handleGameChange(val as string)}
            options={selectOptions}
            showSearch
            optionFilterProp="searchValue"
            popupMatchSelectWidth={360}
            size="middle"
          />
        )}
      </div>

      <div className={styles.inlineGroup}>
        <span className={styles.inlineLabel}>
          <ThunderboltOutlined className={styles.inlineLabelIcon} />
          <FormattedMessage id="component.gameSelector.envLabel" defaultMessage="环境" />
        </span>
        {envOptions.length === 0 ? (
          <span className={styles.emptyHint}>
            <FormattedMessage
              id="component.gameSelector.envEmptyHint"
              defaultMessage="未配置可用环境"
            />
          </span>
        ) : (
          <Select
            data-testid="env-selector"
            aria-label={intl.formatMessage({
              id: 'component.gameSelector.envLabel',
              defaultMessage: '环境',
            })}
            className={styles.envSelect}
            value={currentEnv}
            placeholder={intl.formatMessage({
              id: 'component.gameSelector.envPlaceholder',
              defaultMessage: '选择环境',
            })}
            onChange={(val) => handleEnvChange(val as string)}
            options={envSelectOptions}
            showSearch
            optionFilterProp="searchValue"
            size="middle"
          />
        )}
      </div>
    </div>
  );

  if (variant === 'mobile') {
    return (
      <>
        <Button
          type="text"
          className={classNames(styles.mobileTrigger, className)}
          onClick={() => setDrawerOpen(true)}
        >
          <span className={styles.mobileTriggerInner}>
            <span className={styles.mobileTriggerMain}>
              <GameIcon icon={activeGame?.icon} name={activeAlias} size={GAME_ICON_SIZE.sm} />
              <span className={styles.mobileTriggerText}>{activeAlias}</span>
            </span>
            <span className={styles.mobileTriggerEnv}>
              <ThunderboltOutlined />
              <span>{activeEnvLabel}</span>
            </span>
          </span>
        </Button>
        <Drawer
          title={intl.formatMessage({
            id: 'component.gameSelector.mobileDrawerTitle',
            defaultMessage: '选择作用域',
          })}
          placement="bottom"
          size="auto"
          open={drawerOpen}
          onClose={() => setDrawerOpen(false)}
          className={styles.mobileDrawer}
        >
          <div className={styles.mobileDrawerSummary}>
            <div className={styles.mobileSummaryLabel}>
              <FormattedMessage
                id="component.gameSelector.mobileSummaryLabel"
                defaultMessage="当前游戏"
              />
            </div>
            <div className={styles.mobileSummaryValue}>
              <GameIcon icon={activeGame?.icon} name={activeAlias} size={GAME_ICON_SIZE.md} />
              <span>{activeAlias}</span>
            </div>
            <div className={styles.mobileSummaryMeta}>{activeEnvLabel}</div>
          </div>
          {selectorPanel}
        </Drawer>
      </>
    );
  }

  return selectorPanel;
};

export default GameSelector;
