// Aggregates all en-US namespace files (umi only discovers the root-level en-US.ts; subdirectories must be wired up explicitly here)
import adminLogs from './en-US/adminLogs';
import analyticsBehavior from './en-US/analyticsBehavior';
import analyticsInvocations from './en-US/analyticsInvocations';
import analyticsContext from './en-US/analyticsContext';
import analyticsLevels from './en-US/analyticsLevels';
import analyticsOverview from './en-US/analyticsOverview';
import analyticsPayments from './en-US/analyticsPayments';
import analyticsRealtime from './en-US/analyticsRealtime';
import analyticsRetention from './en-US/analyticsRetention';
import app from './en-US/app';
import approvals from './en-US/approvals';
import assignments from './en-US/assignments';
import component from './en-US/component';
import consolePage from './en-US/consolePage';
import devBugs from './en-US/devBugs';
import devConfigExplorer from './en-US/devConfigExplorer';
import devHotpatches from './en-US/devHotpatches';
import devReleases from './en-US/devReleases';
import devTools from './en-US/devTools';
import devCicd from './en-US/devCicd';
import extensionsAgentSync from './en-US/extensionsAgentSync';
import extensionsDomainEntry from './en-US/extensionsDomainEntry';
import extensionsInstallations from './en-US/extensionsInstallations';
import extensionsStore from './en-US/extensionsStore';
import functionsDetail from './en-US/functionsDetail';
import functionsDirectory from './en-US/functionsDirectory';
import functionsExecutionLogs from './en-US/functionsExecutionLogs';
import functionsHistory from './en-US/functionsHistory';
import functionsInstances from './en-US/functionsInstances';
import functionsInvoke from './en-US/functionsInvoke';
import functionsSdk from './en-US/functionsSdk';
import functionsWarnings from './en-US/functionsWarnings';
import gameSelector from './en-US/gameSelector';
import gamesEnvs from './en-US/gamesEnvs';
import gamesManage from './en-US/gamesManage';
import globalHeader from './en-US/globalHeader';
import menu from './en-US/menu';
import menuManagement from './en-US/menuManagement';
import mergeConflictModal from './en-US/mergeConflictModal';
import openapiSources from './en-US/openapiSources';
import operationsConfigs from './en-US/operationsConfigs';
import incidentReports from './en-US/incidentReports';
import opsAgents from './en-US/opsAgents';
import opsAlerts from './en-US/opsAlerts';
import opsAnalyticsFilters from './en-US/opsAnalyticsFilters';
import opsBackups from './en-US/opsBackups';
import opsCertificates from './en-US/opsCertificates';
import opsCluster from './en-US/opsCluster';
import opsDBMonitor from './en-US/opsDBMonitor';
import opsJobs from './en-US/opsJobs';
import opsLBMonitor from './en-US/opsLBMonitor';
import opsCapture from './en-US/opsCapture';
import opsNodes from './en-US/opsNodes';
import opsNotifications from './en-US/opsNotifications';
import opsRateLimits from './en-US/opsRateLimits';
import opsSchedules from './en-US/opsSchedules';
import opsStatus from './en-US/opsStatus';
import opsTerms from './en-US/opsTerms';
import pageEditor from './en-US/pageEditor';
import pageRenderer from './en-US/pageRenderer';
import pageStudio from './en-US/pageStudio';
import pageStudioCompiler from './en-US/pageStudioCompiler';
import pageStudioEditor from './en-US/pageStudioEditor';
import pageStudioStudio from './en-US/pageStudioStudio';
import pageWorkflowGuide from './en-US/pageWorkflowGuide';
import pages from './en-US/pages';
import permissionsConfig from './en-US/permissionsConfig';
import permissionsRoles from './en-US/permissionsRoles';
import permissionsUsers from './en-US/permissionsUsers';
import profile from './en-US/profile';
import profileMfa from './en-US/profileMfa';
import proposalInbox from './en-US/proposalInbox';
import pwa from './en-US/pwa';
import selectorSync from './en-US/selectorSync';
import resourceCatalog from './en-US/resourceCatalog';
import resourceRenderer from './en-US/resourceRenderer';
import schemaFormRenderer from './en-US/schemaFormRenderer';
import services from './en-US/services';
import settingDrawer from './en-US/settingDrawer';
import settings from './en-US/settings';
import supportFaq from './en-US/supportFaq';
import supportFeedback from './en-US/supportFeedback';
import systemExcelConfig from './en-US/systemExcelConfig';
import systemSiteSettings from './en-US/systemSiteSettings';
import telemetry from './en-US/telemetry';
import tickets from './en-US/tickets';
import utils from './en-US/utils';

export default {
  'navBar.lang': 'Languages',
  'layout.user.link.help': 'Help',
  'layout.user.link.privacy': 'Privacy',
  'layout.user.link.terms': 'Terms',
  'app.preview.down.block': 'Download this page to your local project',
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
  ...gamesManage,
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
  ...opsCertificates,
  ...opsCluster,
  ...opsDBMonitor,
  ...opsJobs,
  ...opsLBMonitor,
  ...opsCapture,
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
