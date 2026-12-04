import React from 'react';
import { Avatar, theme } from 'antd';
import { normalizeAvatarSrc } from '@/pages/Profile/shared';

/**
 * User avatar: the real avatar wins; with none, a placeholder built from the **name's initials**.
 *
 * Why not a generic icon placeholder (it used to be `<UserOutlined />`): with several users on one screen
 * an icon placeholder gives no clue at all about who is who, while initials at least map to a person; and different
 * users have different initials, naturally avoiding "looks like the same fake picture" (docs/BUGS.md BUG-012).
 *
 * Normalization happens once: `src` and "whether to show the placeholder" must use the **same** judged value.
 * Previously `src` went through normalizeAvatarSrc while `icon` judged the raw value directly, so a whitespace-only
 * string produced neither an image nor a placeholder (rendered as an empty circle).
 */
export type UserAvatarProps = {
  /** The avatar URL returned by the backend; empty string/whitespace/unset all fall to the initials placeholder */
  src?: string | null;
  /** The display name joining the initials computation (preferred) */
  name?: string | null;
  /** The login name joining the initials computation (fallback when name is empty) */
  username?: string | null;
  size?: number;
  className?: string;
  style?: React.CSSProperties;
  alt?: string;
};

/**
 * Takes the placeholder text: for Chinese/Japanese etc. take the "first character"; for English take the capitalized
 * first letter; at most 2 characters.
 *
 * The rules are deliberately simple and predictable:
 * - trim leading/trailing whitespace;
 * - a multi-word name separated by whitespace ("John Ronald Reuel Tolkien") takes initials -> "JR";
 * - continuous text ("Jane") takes the first character -> "J";
 * - everything empty -> "?".
 */
export function avatarInitials(name?: string | null, username?: string | null): string {
  const source = (name ?? '').trim() || (username ?? '').trim();
  if (!source) return '?';

  const words = source.split(/\s+/).filter(Boolean);
  if (words.length > 1) {
    return words
      .slice(0, 2)
      .map((w) => Array.from(w)[0] ?? '')
      .join('')
      .toUpperCase();
  }
  const chars = Array.from(source);
  // Continuous text: Chinese etc. take the first character; a pure-ASCII word takes the first letter.
  return chars.length > 1 && /^[A-Za-z]/.test(source)
    ? (chars[0] as string).toUpperCase()
    : (chars[0] as string);
}

/**
 * The initials-placeholder visual block. Exported separately so unit tests can assert the text directly,
 * without depending on antd's rendering structure.
 */
export function AvatarFallback({
  initials,
  size,
}: {
  initials: string;
  size?: number;
}): React.ReactElement {
  const { token } = theme.useToken();
  const fontSize = size ? Math.max(12, Math.round(size * 0.4)) : undefined;
  return (
    <div
      data-testid="avatar-fallback"
      style={{
        width: size,
        height: size,
        borderRadius: '50%',
        display: 'flex',
        alignItems: 'center',
        justifyContent: 'center',
        background: token.colorFillTertiary,
        color: token.colorTextSecondary,
        fontSize,
        fontWeight: 600,
        lineHeight: 1,
        userSelect: 'none',
        overflow: 'hidden',
      }}
    >
      {initials}
    </div>
  );
}

const UserAvatar: React.FC<UserAvatarProps> = ({
  src,
  name,
  username,
  size,
  className,
  style,
  alt,
}) => {
  const normalized = normalizeAvatarSrc(src);
  const initials = avatarInitials(name, username);

  return (
    <Avatar
      size={size}
      className={className}
      style={style}
      // src is passed only with a real avatar; an empty string makes the browser treat <img src=""> as a request for the current page
      src={normalized}
      alt={alt}
      // With no avatar, use the initials block. src / placeholder share one normalized result, so the two judgments
      // cannot disagree and render an empty circle.
      icon={normalized ? undefined : <AvatarFallback initials={initials} size={size} />}
      data-testid="user-avatar"
      data-avatar-src={normalized ?? ''}
    />
  );
};

export default React.memo(UserAvatar);
