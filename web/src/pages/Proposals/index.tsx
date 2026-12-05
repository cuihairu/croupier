import { useEffect } from 'react';
import { history, useLocation } from '@umijs/max';

/** Kept for legacy links; page proposals live only under the Page Studio workbench entry. */
export default function ProposalsPage() {
  const location = useLocation();

  useEffect(() => {
    history.replace(`/functions/pages${location.search}`);
  }, [location.search]);

  return null;
}
