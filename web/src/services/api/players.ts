import { request } from '@umijs/max';

// Player type definitions
export interface Player {
  id: number;
  username: string;
  nickname: string;
  email: string;
  phone: string;
  gameId: string;
  status: number; // 1:active 0:banned 2:suspended
  balance: number; // game currencies
  level: number;
  vip: number;
  createdAt: string;
  updatedAt: string;
}

export interface PlayersListResponse {
  items: Player[];
  total: number;
  page: number;
  pageSize: number;
}

export interface PlayerCreateRequest {
  username: string;
  password: string;
  nickname?: string;
  email?: string;
  phone?: string;
  gameId: string;
}

export interface PlayerUpdateRequest {
  nickname?: string;
  email?: string;
  phone?: string;
  status?: number;
  level?: number;
  vip?: number;
}

export interface PlayerBalanceRequest {
  amount: number;
  reason: string;
}

// RESTful: list players
export async function listPlayers(params: {
  page?: number;
  pageSize?: number;
  gameId?: string;
  search?: string;
  status?: number;
  level?: number;
  vip?: number;
}) {
  return request<PlayersListResponse>('/api/v1/players', {
    method: 'GET',
    params,
  });
}

// RESTful: create a player
export async function createPlayer(params: PlayerCreateRequest) {
  return request<Player>('/api/v1/players', {
    method: 'POST',
    data: params,
  });
}

// RESTful: get player details
export async function getPlayer(id: string) {
  return request<Player>(`/api/v1/players/${id}`, {
    method: 'GET',
  });
}

// RESTful: update player info
export async function updatePlayer(id: string, params: PlayerUpdateRequest) {
  return request<Player>(`/api/v1/players/${id}`, {
    method: 'PUT',
    data: params,
  });
}

// RESTful: delete a player
export async function deletePlayer(id: string) {
  return request(`/api/v1/players/${id}`, {
    method: 'DELETE',
  });
}

// RESTful: adjust a player's balance
export async function adjustPlayerBalance(id: string, params: PlayerBalanceRequest) {
  return request<Player>(`/api/v1/players/${id}/balance`, {
    method: 'POST',
    data: params,
  });
}
