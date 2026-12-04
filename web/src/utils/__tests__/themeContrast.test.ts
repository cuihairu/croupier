/**
 * SUI-044: the style's theme-appearance scope decision -- readability
 * checks land on the theme tokens.
 *
 * The variants (SUI-031) express only layout/presentation, no colors
 * or fonts; density is expressed through the existing
 * layout/width/groups pure-presentation keys. A style is therefore
 * theme-independent -- it inherits the current theme set's tokens.
 * This test resolves getAntdThemeConfig into rendered values through
 * antd 6's theme.getDesignToken (the dark algorithm re-runs the
 * palette derivation on hex seeds, e.g. #4096ff -> #3983dc and
 * #b8556b -> #9f4b5e; computing contrast from the seed values is
 * wrong), and asserts for the four combinations (blue/inkpink x
 * light/dark) that the form's actually rendered text/control color
 * pairs are all >=4.5:1 (WCAG AA body text). It guards the contrast
 * red line of web/src/utils/antdThemeConfig.ts: a theme-set or
 * light/dark change that falls below AA turns this suite red.
 */
import { theme } from 'antd';
import { getAntdThemeConfig } from '../antdThemeConfig';
import type { ResolvedTheme, ThemePreset } from '../themeMode';

/** Parse a CSS color into [r, g, b, alpha] (the #rgb/#rrggbb and rgb()/rgba() shapes). */
function toRgb(color: string): [number, number, number, number] {
  const value = color.trim();
  if (value.startsWith('#')) {
    const hex = value.slice(1);
    const full =
      hex.length === 3
        ? hex
            .split('')
            .map((c) => c + c)
            .join('')
        : hex;
    return [
      parseInt(full.slice(0, 2), 16),
      parseInt(full.slice(2, 4), 16),
      parseInt(full.slice(4, 6), 16),
      1,
    ];
  }
  const parts = value.match(/[\d.]+/g);
  return [
    Number(parts?.[0] ?? 0),
    Number(parts?.[1] ?? 0),
    Number(parts?.[2] ?? 0),
    Number(parts?.[3] ?? 1),
  ];
}

/** Composite a translucent foreground onto an opaque base (the form container floats above the layout's base color). */
function composite(fg: string, bg: string): string {
  const [r, g, b, a] = toRgb(fg);
  const [br, bgG, bb] = toRgb(bg);
  const mix = (v: number, base: number): number => Math.round(v * a + base * (1 - a));
  const hex = (v: number): string => v.toString(16).padStart(2, '0');
  return `#${hex(mix(r, br))}${hex(mix(g, bgG))}${hex(mix(b, bb))}`;
}

/** WCAG 2.x relative luminance and contrast. */
function luminance(color: string): number {
  const [r, g, b] = toRgb(color).map((v) => {
    const s = v / 255;
    return s <= 0.03928 ? s / 12.92 : Math.pow((s + 0.055) / 1.055, 2.4);
  });
  return 0.2126 * r + 0.7152 * g + 0.0722 * b;
}

function contrast(fg: string, bg: string): number {
  const [x, y] = [luminance(fg), luminance(bg)].sort((a, b) => b - a);
  return (x + 0.05) / (y + 0.05);
}

const COMBINATIONS: Array<{ preset: ThemePreset; resolved: ResolvedTheme }> = [
  { preset: 'blue', resolved: 'light' },
  { preset: 'blue', resolved: 'dark' },
  { preset: 'inkpink', resolved: 'light' },
  { preset: 'inkpink', resolved: 'dark' },
];

interface ContrastCase {
  preset: ThemePreset;
  resolved: ResolvedTheme;
  pair: string;
  ratio: number;
}

/** The four combinations x the form's actually rendered color pairs; compute each one's rendered-value contrast. */
const CASES: ContrastCase[] = COMBINATIONS.flatMap(({ preset, resolved }) => {
  // the same resolution conventions as <ThemeSync>: the theme config -> getDesignToken rendered values
  const config = getAntdThemeConfig(preset, resolved);
  const tokens = theme.getDesignToken(config);
  // the primary button has an independent Button-domain step-down in the theme config (blue light #1677ff -> #0958d9),
  // and getDesignToken does not expand component tokens, so take the component domain's declared value, or the global seed when undeclared.
  const buttonSeed = config.components?.Button?.colorPrimary || tokens.colorPrimary;
  // the form container's base color: colorBgContainer (composited onto the layout base color when translucent);
  // the layout base color takes colorBgLayout, falling back to antd's default base by light/dark when absent
  const pageBg = tokens.colorBgLayout || (resolved === 'dark' ? '#141414' : '#ffffff');
  const surface = composite(tokens.colorBgContainer, pageBg);
  const pairs: Array<[string, number]> = [
    ['link', contrast(tokens.colorLink, surface)],
    ['secondary', contrast(composite(tokens.colorTextSecondary, surface), surface)],
    ['placeholder', contrast(composite(tokens.colorTextPlaceholder, surface), surface)],
    ['primary-button-white', contrast('#ffffff', buttonSeed)],
  ];
  return pairs.map(([pair, ratio]) => ({ preset, resolved, pair, ratio }));
});

describe('SUI-044: 同一风格在亮暗主题下的可读性（四套组合 AA）', () => {
  it.each(CASES)('$preset · $resolved · $pair ≥ 4.5:1', ({ ratio }) => {
    expect(ratio).toBeGreaterThanOrEqual(4.5);
  });
});
