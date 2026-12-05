import OpsAgentsPage from '.';
import DevopsSessionsPanel from './DevopsSessionsPanel';

/** devops instances page: shared page skeleton for the four agent roles plus
 * the session panel (AGENT-003). The session panel is a typed responsibility
 * block attached after the instance list, under the same scope header
 * (section 3 shared layout). */
export default function DevopsAgentsPage() {
  return (
    <OpsAgentsPage agentType="devops">
      <DevopsSessionsPanel />
    </OpsAgentsPage>
  );
}
