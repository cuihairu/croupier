/**
 * LandingRedirect - role-capability landing for the root path (GUX-002/GUX-003).
 *
 * Entering the system no longer falls to the product-introduction page (the
 * former Welcome); it redirects to the first workspace the current
 * permissions allow: operations -> the operations console; development ->
 * the function catalog; platform -> system administration; none visible ->
 * the personal center (password change / messages). Permissions are derived
 * from the profile at bootstrap time; this page only reads them and issues
 * no requests.
 */

import { useEffect, useMemo } from 'react';
import { history, useAccess } from '@umijs/max';
import { Spin } from 'antd';

type LandingAccess = {
  canConsoleRead?: boolean;
  canFunctionsRead?: boolean;
  canSystemConfigRead?: boolean;
};

export default function LandingRedirect() {
  const access = useAccess() as LandingAccess;

  const target = useMemo(() => {
    if (access.canConsoleRead) return '/console/home';
    if (access.canFunctionsRead) return '/functions/catalog';
    if (access.canSystemConfigRead) return '/system';
    return '/account';
  }, [access.canConsoleRead, access.canFunctionsRead, access.canSystemConfigRead]);

  useEffect(() => {
    history.replace(target);
  }, [target]);

  return (
    <div style={{ display: 'flex', justifyContent: 'center', padding: '120px 0' }}>
      <Spin size="large" />
    </div>
  );
}
