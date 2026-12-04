import { request } from '@umijs/max';
import {
  getCaptureGates,
  listCaptureGatesVersions,
  publishCaptureGates,
  rollbackCaptureGates,
  validateCaptureGates,
} from './opsCapture';

jest.mock('@umijs/max', () => ({ request: jest.fn() }));

const mockedRequest = request as jest.MockedFunction<typeof request>;

// Authorization is injected uniformly by the requestErrorConfig request interceptor; the top-bar game/env
// scope headers likewise go through the global interceptor -- the adapter layer only owns the URL/method/param shape.
describe('opsCapture service', () => {
  it('getCaptureGates: GET /api/v1/ops/capture/gates', async () => {
    mockedRequest.mockResolvedValueOnce({
      key: 'capture.gates',
      version: 2,
      content: '{}',
    });
    await expect(getCaptureGates()).resolves.toEqual({
      key: 'capture.gates',
      version: 2,
      content: '{}',
    });
    expect(mockedRequest).toHaveBeenCalledWith('/api/v1/ops/capture/gates');
  });

  it('publishCaptureGates: PUT with content+message', async () => {
    mockedRequest.mockResolvedValueOnce({ version: 3 });
    await expect(
      publishCaptureGates({ content: '{"reconcile":{"rules":[]}}', message: 'first' }),
    ).resolves.toEqual({ version: 3 });
    expect(mockedRequest).toHaveBeenCalledWith('/api/v1/ops/capture/gates', {
      method: 'PUT',
      data: { content: '{"reconcile":{"rules":[]}}', message: 'first' },
    });
  });

  it('publishCaptureGates: message omitted stays undefined', async () => {
    mockedRequest.mockResolvedValueOnce({ version: 4 });
    await publishCaptureGates({ content: '{}' });
    expect(mockedRequest).toHaveBeenCalledWith('/api/v1/ops/capture/gates', {
      method: 'PUT',
      data: { content: '{}', message: undefined },
    });
  });

  it('publishCaptureGates: baseVersion optimistic-lock baseline passes through', async () => {
    mockedRequest.mockResolvedValueOnce({ version: 5 });
    await publishCaptureGates({ content: '{}', baseVersion: 4 });
    expect(mockedRequest).toHaveBeenCalledWith('/api/v1/ops/capture/gates', {
      method: 'PUT',
      data: { content: '{}', baseVersion: 4 },
    });
  });

  it('listCaptureGatesVersions: GET /versions', async () => {
    mockedRequest.mockResolvedValueOnce([
      {
        version: 3,
        message: 'rollback from version 1',
        createdBy: 'admin',
        updatedAt: '2026-10-11 10:00:00',
      },
    ]);
    await expect(listCaptureGatesVersions()).resolves.toHaveLength(1);
    expect(mockedRequest).toHaveBeenCalledWith('/api/v1/ops/capture/gates/versions');
  });

  it('validateCaptureGates: POST /validate dry-run（无 scope 依赖）', async () => {
    mockedRequest.mockResolvedValueOnce({
      valid: true,
      reconcile: 1,
      cepOffHours: 0,
      cepBurst: 0,
      cepProbing: 0,
      lineage: 1,
      eventOps: 2,
    });
    await expect(validateCaptureGates('{"reconcile":{"rules":[]}}')).resolves.toMatchObject({
      valid: true,
      reconcile: 1,
    });
    expect(mockedRequest).toHaveBeenCalledWith('/api/v1/ops/capture/gates/validate', {
      method: 'POST',
      data: { content: '{"reconcile":{"rules":[]}}' },
    });
  });

  it('rollbackCaptureGates: POST /rollback with version', async () => {
    mockedRequest.mockResolvedValueOnce({ version: 4 });
    await expect(rollbackCaptureGates({ version: 1 })).resolves.toEqual({ version: 4 });
    expect(mockedRequest).toHaveBeenCalledWith('/api/v1/ops/capture/gates/rollback', {
      method: 'POST',
      data: { version: 1 },
    });
  });
});
