import { hydrateScope } from '@/stores/scope';
import { fetchServerFeatures, type ServerFeatures } from '@/services/api/features';

export type InitialCurrentUser = {
  name?: string;
  userid?: string;
  access?: string;
  roles?: string[];
  avatar?: string;
  /** Display name: needed for the initial-letter placeholder; falls back to name/userid when absent */
  nickname?: string;
};

export type RuntimeInitialState = {
  currentUser?: InitialCurrentUser;
  features?: ServerFeatures;
};

export async function loadAuthedInitialState(
  fetchUserInfo: () => Promise<InitialCurrentUser | undefined>,
): Promise<RuntimeInitialState> {
  const currentUser = await fetchUserInfo();
  if (!currentUser) {
    return {
      currentUser: undefined,
    };
  }
  hydrateScope();
  // Feature flags come from the public meta endpoint; fail-open inside.
  const features = await fetchServerFeatures();
  return {
    currentUser,
    features,
  };
}
