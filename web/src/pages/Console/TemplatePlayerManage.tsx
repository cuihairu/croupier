/**
 * Console/TemplatePlayerManage - player-management CRUD template preview
 *
 * Route: /console/templates/player-manage
 * Renders the full CRUD template (list/detail/ban/recharge/mail) with the
 * built-in demo executor, for style and interaction preview only; no real
 * function invocations are triggered.
 */

import PlayerManageTemplate from '@/components/PageRenderer/templates/playerManage';

export default function TemplatePlayerManagePage() {
  return <PlayerManageTemplate />;
}
