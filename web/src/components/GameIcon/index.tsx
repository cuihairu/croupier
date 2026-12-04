/**
 * GameIcon game icon: prefers rendering the game profile's icon field (games.icon, a URL);
 * when there is no icon or loading fails it always falls back to the built-in colorful dice
 * placeholder image (the design asset /dice-fallback.svg; recoloring/reshaping/swapping it out is not allowed).
 * Renders small sizes (24/32) rounded; the spec cap is 64x64, auto-clamped beyond that.
 */
import React, { useEffect, useState } from 'react';
import classNames from 'classnames';
import styles from './index.less';

export const DICE_FALLBACK_SRC = '/dice-fallback.svg';

/** The size spec cap (px) */
export const GAME_ICON_MAX_SIZE = 64;
/** The size spec floor (px), guarding against mistaken 0/negatives */
export const GAME_ICON_MIN_SIZE = 16;

/** Common sizes: lists/dropdowns 24, current selection/summary 32 */
export const GAME_ICON_SIZE = { sm: 24, md: 32 } as const;

export function clampGameIconSize(px: number): number {
  return Math.min(Math.max(Math.round(px), GAME_ICON_MIN_SIZE), GAME_ICON_MAX_SIZE);
}

type GameIconProps = {
  /** The game profile's icon field (URL/path); empty values fall back to the dice */
  icon?: string;
  /** The game name, used for the alt accessibility copy */
  name?: string;
  /** The render size (square edge, px); default 24, clamped to [16, 64] */
  size?: number;
  className?: string;
};

const GameIcon: React.FC<GameIconProps> = ({ icon, name, size = GAME_ICON_SIZE.sm, className }) => {
  const [failed, setFailed] = useState(false);

  // Reset the failure state when the icon value changes (component reuse switching games), giving the new URL a fresh load chance
  useEffect(() => {
    setFailed(false);
  }, [icon]);

  const clamped = clampGameIconSize(size);
  const src = !icon || failed ? DICE_FALLBACK_SRC : icon;

  return (
    <img
      src={src}
      alt={name ? `${name} icon` : 'game icon'}
      width={clamped}
      height={clamped}
      className={classNames(styles.gameIcon, className)}
      onError={() => setFailed(true)}
      loading="lazy"
      draggable={false}
    />
  );
};

export default GameIcon;
