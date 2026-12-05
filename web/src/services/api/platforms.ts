import { request } from '@umijs/max';
import type { JSONValue } from '@/types/dashboard';

const BASE = '/api/v1/platforms';

export interface PlatformInfo {
  name: string;
  version?: string;
  enabled: boolean;
  methods: string[];
  source?: 'extension' | string;
}

export interface CallPlatformRequest {
  platform: string;
  method: string;
  request: string;
}

export interface CallPlatformResponse {
  response?: JSONValue;
  source?: 'extension' | string;
}

// List all platforms
export async function listPlatforms() {
  return request<{ platforms: PlatformInfo[] }>(BASE);
}

// List the methods a given platform supports
export async function listPlatformMethods(platformName: string) {
  return request<{ methods: string[]; source?: string }>(`${BASE}/${platformName}/methods`);
}

// Call a third-party platform API
export async function callPlatform(data: CallPlatformRequest) {
  return request<CallPlatformResponse>(`${BASE}/call`, {
    method: 'POST',
    data,
  });
}
