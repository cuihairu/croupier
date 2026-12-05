import DefaultTheme from "vitepress/theme-without-fonts";
import HomeCarousel from "./HomeCarousel.vue";
import ArchitectureDiagram from "./ArchitectureDiagram.vue";
import "../styles/index.scss";
import "./custom.css";

// The home carousel no longer goes through the Layout slot: per the
// 2026-10-22 owner directive, the "Interface Preview" entry moved under the
// "What is Croupier" group, and index.md / zh/index.md host <HomeCarousel />
// directly. This file only registers it globally for markdown use.
export default {
  ...DefaultTheme,
  enhanceApp({ app }) {
    app.component("HomeCarousel", HomeCarousel);
    app.component("ArchitectureDiagram", ArchitectureDiagram);
  },
};
