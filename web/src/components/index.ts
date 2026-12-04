/**
 * This file is the component catalog
 * Its purpose is to manage the outward-facing component exports in one place, for easy grouping
 */
/**
 * Layout components
 */
import Footer from './Footer';
import { Question, SelectLang } from './RightContent';
import { AvatarDropdown, AvatarName } from './RightContent/AvatarDropdown';
import {
  SummaryOverview,
  StandardFilterBar,
  StandardListSection,
  PageStatePanel,
  DASHBOARD_PAGE_TOKENS,
} from './StandardPage';

/**
 * Dashboard PageSpec components
 */
import PageRenderer from './PageRenderer';
import ResourcePageRenderer from './PageRenderer/ResourcePageRenderer';
import OperationPageRenderer from './PageRenderer/OperationPageRenderer';
import TaskPageRenderer from './PageRenderer/TaskPageRenderer';
import ReportPageRenderer from './PageRenderer/ReportPageRenderer';
import SchemaFormRenderer from './SchemaFormRenderer';
import PlayerManageTemplate, {
  playerManagePageSpec,
  createPlayerManageDemoExecute,
} from './PageRenderer/templates/playerManage';

/**
 * Theme components
 */
import { ThemeSync } from './ThemeSync';
import { ThemeToggle } from './ThemeToggle';

export {
  Footer,
  Question,
  SelectLang,
  AvatarDropdown,
  AvatarName,
  StandardFilterBar,
  SummaryOverview,
  StandardListSection,
  PageStatePanel,
  DASHBOARD_PAGE_TOKENS,
  // Dashboard PageSpec
  PageRenderer,
  ResourcePageRenderer,
  OperationPageRenderer,
  TaskPageRenderer,
  ReportPageRenderer,
  SchemaFormRenderer,
  // CRUD templates
  PlayerManageTemplate,
  playerManagePageSpec,
  createPlayerManageDemoExecute,
  // Theme
  ThemeSync,
  ThemeToggle,
};
