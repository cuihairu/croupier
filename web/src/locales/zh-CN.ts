// Aggregates all zh-CN namespace files (umi only discovers the root-level zh-CN.ts; subdirectory files must be wired up explicitly here)
import adminLogs from './zh-CN/adminLogs';
import analyticsBehavior from './zh-CN/analyticsBehavior';
import analyticsInvocations from './zh-CN/analyticsInvocations';
import analyticsContext from './zh-CN/analyticsContext';
import analyticsLevels from './zh-CN/analyticsLevels';
import analyticsOverview from './zh-CN/analyticsOverview';
import analyticsPayments from './zh-CN/analyticsPayments';
import analyticsRealtime from './zh-CN/analyticsRealtime';
import analyticsRetention from './zh-CN/analyticsRetention';
import app from './zh-CN/app';
import approvals from './zh-CN/approvals';
import assignments from './zh-CN/assignments';
import component from './zh-CN/component';
import consolePage from './zh-CN/consolePage';
import devBugs from './zh-CN/devBugs';
import devConfigExplorer from './zh-CN/devConfigExplorer';
import devHotpatches from './zh-CN/devHotpatches';
import devReleases from './zh-CN/devReleases';
import devTools from './zh-CN/devTools';
import devCicd from './zh-CN/devCicd';
import extensionsAgentSync from './zh-CN/extensionsAgentSync';
import extensionsDomainEntry from './zh-CN/extensionsDomainEntry';
import extensionsInstallations from './zh-CN/extensionsInstallations';
import extensionsStore from './zh-CN/extensionsStore';
import functionsDetail from './zh-CN/functionsDetail';
import functionsDirectory from './zh-CN/functionsDirectory';
import functionsExecutionLogs from './zh-CN/functionsExecutionLogs';
import functionsHistory from './zh-CN/functionsHistory';
import functionsInstances from './zh-CN/functionsInstances';
import functionsInvoke from './zh-CN/functionsInvoke';
import functionsSdk from './zh-CN/functionsSdk';
import functionsWarnings from './zh-CN/functionsWarnings';
import gameSelector from './zh-CN/gameSelector';
import gamesEnvs from './zh-CN/gamesEnvs';
import globalHeader from './zh-CN/globalHeader';
import menu from './zh-CN/menu';
import menuManagement from './zh-CN/menuManagement';
import mergeConflictModal from './zh-CN/mergeConflictModal';
import openapiSources from './zh-CN/openapiSources';
import operationsConfigs from './zh-CN/operationsConfigs';
import incidentReports from './zh-CN/incidentReports';
import opsAgents from './zh-CN/opsAgents';
import opsAlerts from './zh-CN/opsAlerts';
import opsAnalyticsFilters from './zh-CN/opsAnalyticsFilters';
import opsBackups from './zh-CN/opsBackups';
import opsCapture from './zh-CN/opsCapture';
import opsCertificates from './zh-CN/opsCertificates';
import opsCluster from './zh-CN/opsCluster';
import opsDBMonitor from './zh-CN/opsDBMonitor';
import opsJobs from './zh-CN/opsJobs';
import opsLBMonitor from './zh-CN/opsLBMonitor';
import opsNodes from './zh-CN/opsNodes';
import opsNotifications from './zh-CN/opsNotifications';
import opsRateLimits from './zh-CN/opsRateLimits';
import opsSchedules from './zh-CN/opsSchedules';
import opsStatus from './zh-CN/opsStatus';
import opsTerms from './zh-CN/opsTerms';
import pageEditor from './zh-CN/pageEditor';
import pageRenderer from './zh-CN/pageRenderer';
import pageStudio from './zh-CN/pageStudio';
import pageStudioCompiler from './zh-CN/pageStudioCompiler';
import pageStudioEditor from './zh-CN/pageStudioEditor';
import pageStudioStudio from './zh-CN/pageStudioStudio';
import pageWorkflowGuide from './zh-CN/pageWorkflowGuide';
import pages from './zh-CN/pages';
import permissionsConfig from './zh-CN/permissionsConfig';
import permissionsRoles from './zh-CN/permissionsRoles';
import permissionsUsers from './zh-CN/permissionsUsers';
import profile from './zh-CN/profile';
import profileMfa from './zh-CN/profileMfa';
import proposalInbox from './zh-CN/proposalInbox';
import pwa from './zh-CN/pwa';
import selectorSync from './zh-CN/selectorSync';
import resourceCatalog from './zh-CN/resourceCatalog';
import resourceRenderer from './zh-CN/resourceRenderer';
import schemaFormRenderer from './zh-CN/schemaFormRenderer';
import services from './zh-CN/services';
import settingDrawer from './zh-CN/settingDrawer';
import settings from './zh-CN/settings';
import supportFaq from './zh-CN/supportFaq';
import supportFeedback from './zh-CN/supportFeedback';
import systemExcelConfig from './zh-CN/systemExcelConfig';
import systemSiteSettings from './zh-CN/systemSiteSettings';
import telemetry from './zh-CN/telemetry';
import tickets from './zh-CN/tickets';
import utils from './zh-CN/utils';

export default {
  'navBar.lang': '语言',
  'layout.user.link.help': '帮助',
  'layout.user.link.privacy': '隐私',
  'layout.user.link.terms': '条款',
  'app.preview.down.block': '下载此页面到本地项目',
  ...adminLogs,
  ...analyticsBehavior,
  ...analyticsInvocations,
  ...analyticsLevels,
  ...analyticsOverview,
  ...analyticsContext,
  ...analyticsPayments,
  ...analyticsRealtime,
  ...analyticsRetention,
  ...app,
  ...approvals,
  ...assignments,
  ...component,
  ...consolePage,
  ...devBugs,
  ...devConfigExplorer,
  ...devHotpatches,
  ...devReleases,
  ...devTools,
  ...devCicd,
  ...extensionsAgentSync,
  ...extensionsDomainEntry,
  ...extensionsInstallations,
  ...extensionsStore,
  ...functionsDetail,
  ...functionsDirectory,
  ...functionsExecutionLogs,
  ...functionsHistory,
  ...functionsInstances,
  ...functionsInvoke,
  ...functionsSdk,
  ...functionsWarnings,
  ...gameSelector,
  ...gamesEnvs,
  ...globalHeader,
  ...menu,
  ...menuManagement,
  ...mergeConflictModal,
  ...openapiSources,
  ...operationsConfigs,
  ...incidentReports,
  ...opsAgents,
  ...opsAlerts,
  ...opsAnalyticsFilters,
  ...opsBackups,
  ...opsCapture,
  ...opsCertificates,
  ...opsCluster,
  ...opsDBMonitor,
  ...opsJobs,
  ...opsLBMonitor,
  ...opsNodes,
  ...opsNotifications,
  ...opsRateLimits,
  ...opsSchedules,
  ...opsStatus,
  ...opsTerms,
  ...pageEditor,
  ...pageRenderer,
  ...pageStudio,
  ...pageStudioCompiler,
  ...pageStudioEditor,
  ...pageStudioStudio,
  ...pageWorkflowGuide,
  ...pages,
  ...permissionsConfig,
  ...permissionsRoles,
  ...permissionsUsers,
  ...profile,
  ...profileMfa,
  ...proposalInbox,
  ...pwa,
  ...selectorSync,
  ...resourceCatalog,
  ...resourceRenderer,
  ...schemaFormRenderer,
  ...services,
  ...settingDrawer,
  ...settings,
  ...supportFaq,
  ...supportFeedback,
  ...systemExcelConfig,
  ...systemSiteSettings,
  ...telemetry,
  ...tickets,
  ...utils,
};
