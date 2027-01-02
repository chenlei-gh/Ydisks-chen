// @vitest-environment jsdom
import { act, renderHook, waitFor } from '@testing-library/react';
import { beforeEach, describe, expect, test, vi } from 'vitest';
import {
  exchangeSourcing1688OAuth,
  getSourcing1688Settings,
  refreshSourcing1688OAuth,
  saveSourcing1688Settings,
  startSourcing1688OAuth,
  testSourcing1688Connection,
  type Sourcing1688Status,
  type Sourcing1688TestResult,
} from './api';
import { useSourcing1688Settings } from './useSourcing1688Settings';

vi.mock('./api', /* settingsApiMock 提供 1688 Hook 的可控替身。 */ () => ({
  getSourcing1688Settings: /* getStatusStub 模拟状态查询接口。 */ vi.fn(),
  saveSourcing1688Settings: /* saveStub 模拟保存/清空接口。 */ vi.fn(),
  testSourcing1688Connection: /* testStub 模拟只读探测接口。 */ vi.fn(),
  startSourcing1688OAuth: /* startOAuthStub 模拟生成官方授权链接接口。 */ vi.fn(),
  exchangeSourcing1688OAuth: /* exchangeOAuthStub 模拟授权码换票接口。 */ vi.fn(),
  refreshSourcing1688OAuth: /* refreshOAuthStub 模拟手动续期令牌接口。 */ vi.fn(),
}));

// getMock 为状态查询接口的受控替身。
const getMock = vi.mocked(getSourcing1688Settings);
// saveMock 为保存/清空接口的受控替身。
const saveMock = vi.mocked(saveSourcing1688Settings);
// testMock 为只读探测接口的受控替身。
const testMock = vi.mocked(testSourcing1688Connection);
// startOAuthMock 为发起官方授权接口的受控替身。
const startOAuthMock = vi.mocked(startSourcing1688OAuth);
// exchangeOAuthMock 为授权码换票接口的受控替身。
const exchangeOAuthMock = vi.mocked(exchangeSourcing1688OAuth);
// refreshOAuthMock 为手动续期接口的受控替身。
const refreshOAuthMock = vi.mocked(refreshSourcing1688OAuth);

/** 构造脱敏 1688 配置状态夹具。 */
const buildStatus = (overrides: Partial<Sourcing1688Status> = {}): Sourcing1688Status => ({
  appKeyConfigured: false,
  appSecretConfigured: false,
  accessTokenConfigured: false,
  refreshTokenConfigured: false,
  configured: false,
  gatewayUrl: 'https://gw.open.1688.com',
  oauthRedirectUri: 'https://auth.1688.com/auth/authCode.htm',
  accessTokenExpiresAt: '',
  refreshTokenExpiresAt: '',
  oauthMemberId: '',
  lastTestStatus: '',
  lastTestErrorKind: '',
  lastTestMessage: '',
  lastTestedAt: '',
  ...overrides,
});

/** 构造只读商品探测结果夹具。 */
const buildTestResult = (overrides: Partial<Sourcing1688TestResult> = {}): Sourcing1688TestResult => ({
  success: true,
  productId: '1234567890',
  title: '示例货源商品',
  priceCents: 1580,
  skuCount: 4,
  moq: 2,
  fetchedAt: '2027-01-02T12:00:00Z',
  errorKind: '',
  errorCode: '',
  errorMessage: '',
  shouldAbort: false,
  ...overrides,
});

/** 创建一个可手动 resolve/reject 的 Promise。 */
const deferred = <T,>() => {
  // resolve、reject 用于在测试中手动结束 Promise。
  let resolve!: (value: T) => void;
  let reject!: (reason: unknown) => void;
  // promise 为待控制的异步结果。
  const promise = new Promise<T>(/* executor 把控制句柄暴露给外部。 */ (res, rej) => {
    resolve = res;
    reject = rej;
  });
  return { promise, resolve, reject };
};

describe('useSourcing1688Settings', /* 验证 1688 独立设置 Hook 的加载、清密、测试、清除与竞态取消。 */ () => {
  beforeEach(/* 每个用例前重置全部 mock 状态并清理 URL 参数。 */ () => {
    vi.clearAllMocks();
    window.history.replaceState(null, '', '/app/settings');
  });

  test('挂载加载脱敏状态并回填网关地址', /* 验证初始读取与默认网关同步。 */ async () => {
    getMock.mockResolvedValue(buildStatus({ appKeyConfigured: true, gatewayUrl: 'https://gw.custom.test' }));
    // hook 保存 Hook 渲染句柄。
    const hook = renderHook(() => useSourcing1688Settings());
    await waitFor(/* 等待状态同步完成。 */ () => expect(hook.result.current.status?.appKeyConfigured).toBe(true));
    expect(hook.result.current.form.gatewayUrl).toBe('https://gw.custom.test');
    expect(hook.result.current.loading).toBe(false);
  });

  test('保存并测试成功后立即清空明文敏感输入', /* 验证保存后明文不滞留内存。 */ async () => {
    getMock.mockResolvedValue(buildStatus());
    saveMock.mockResolvedValue({
      status: buildStatus({
        appKeyConfigured: true,
        appSecretConfigured: true,
        accessTokenConfigured: true,
        configured: true,
        lastTestStatus: 'ok',
      }),
      testResult: buildTestResult(),
    });
    // hook 保存 Hook 渲染句柄。
    const hook = renderHook(() => useSourcing1688Settings());
    await waitFor(/* 等待首次加载完成。 */ () => expect(hook.result.current.loading).toBe(false));

    act(/* 填写模拟凭据与测试商品 ID。 */ () => {
      hook.result.current.updateField('appKey', 'temp-key');
      hook.result.current.updateField('appSecret', 'temp-secret');
      hook.result.current.updateField('accessToken', 'temp-token');
      hook.result.current.updateField('testProductId', '1234567890');
    });

    await act(/* 执行保存并测试连接。 */ async () => {
      await hook.result.current.save(true);
    });

    expect(saveMock).toHaveBeenCalledWith(expect.objectContaining({
      appKey: 'temp-key',
      appSecret: 'temp-secret',
      accessToken: 'temp-token',
      testProductId: '1234567890',
      testAfterSave: true,
    }), expect.anything());
    expect(hook.result.current.form.appKey).toBe('');
    expect(hook.result.current.form.appSecret).toBe('');
    expect(hook.result.current.form.accessToken).toBe('');
    expect(hook.result.current.testResult?.success).toBe(true);
    expect(hook.result.current.notice?.type).toBe('success');
  });

  test('保存但测试失败时仍清空明文并展示错误原因', /* 验证失败反馈与敏感信息清理。 */ async () => {
    getMock.mockResolvedValue(buildStatus());
    saveMock.mockResolvedValue({
      status: buildStatus({ configured: true, lastTestStatus: 'failed', lastTestErrorKind: 'auth' }),
      testResult: buildTestResult({ success: false, errorKind: 'auth', errorMessage: '令牌已过期', shouldAbort: true }),
    });
    // hook 保存 Hook 渲染句柄。
    const hook = renderHook(() => useSourcing1688Settings());
    await waitFor(/* 等待首次加载结束。 */ () => expect(hook.result.current.loading).toBe(false));

    act(/* 输入待保存凭据和合法商品 ID。 */ () => {
      hook.result.current.updateField('appKey', 'k');
      hook.result.current.updateField('appSecret', 's');
      hook.result.current.updateField('accessToken', 't');
      hook.result.current.updateField('testProductId', '1234567890');
    });
    await act(/* 提交保存并测试。 */ async () => {
      await hook.result.current.save(true);
    });

    expect(hook.result.current.form.appSecret).toBe('');
    expect(hook.result.current.form.accessToken).toBe('');
    expect(hook.result.current.notice?.type).toBe('error');
    expect(hook.result.current.notice?.text).toContain('令牌已过期');
  });

  test('独立测试校验商品 ID 并支持清空凭据', /* 验证参数前置拦截与 clear 流程。 */ async () => {
    getMock.mockResolvedValue(buildStatus({ configured: true }));
    testMock.mockResolvedValue(buildTestResult());
    saveMock.mockResolvedValue({ status: buildStatus(), testResult: null });
    // hook 保存 Hook 渲染句柄。
    const hook = renderHook(() => useSourcing1688Settings());
    await waitFor(/* 等待初始加载完成。 */ () => expect(hook.result.current.loading).toBe(false));

    act(/* 输入非法非数字商品 ID。 */ () => {
      hook.result.current.updateField('testProductId', 'abc-123');
    });
    await act(/* 触发测试应被本地拦截。 */ async () => {
      await hook.result.current.runTest();
    });
    expect(testMock).not.toHaveBeenCalled();
    expect(hook.result.current.notice?.type).toBe('error');

    act(/* 改为合法纯数字商品 ID。 */ () => {
      hook.result.current.updateField('testProductId', '1234567890');
    });
    await act(/* 发起只读连接测试。 */ async () => {
      await hook.result.current.runTest();
    });
    expect(testMock).toHaveBeenCalledTimes(1);
    expect(hook.result.current.testResult?.title).toBe('示例货源商品');

    await act(/* 清空全部已保存凭据。 */ async () => {
      await hook.result.current.clearCredentials();
    });
    expect(saveMock).toHaveBeenCalledWith({ clear: true }, expect.anything());
    expect(hook.result.current.status?.configured).toBe(false);
    expect(hook.result.current.testResult).toBeNull();
  });

  test('连续 reload 会取消旧请求并忽略晚到响应', /* 验证竞态取消和代次隔离。 */ async () => {
    // first 控制首次状态查询的完成时机。
    const first = deferred<Sourcing1688Status>();
    // second 控制第二次状态查询的完成时机。
    const second = deferred<Sourcing1688Status>();
    getMock.mockReturnValueOnce(first.promise).mockReturnValueOnce(second.promise);
    // hook 保存 Hook 渲染句柄。
    const hook = renderHook(() => useSourcing1688Settings());
    // firstSignal 为首次请求携带的取消信号。
    const firstSignal = getMock.mock.calls[0][0]?.signal;

    act(/* 触发第二次 reload 覆盖旧请求。 */ () => {
      hook.result.current.reload();
    });
    expect(firstSignal?.aborted).toBe(true);

    await act(/* 先完成新请求。 */ async () => {
      second.resolve(buildStatus({ configured: true, gatewayUrl: 'https://new.gw.test' }));
      await Promise.resolve();
    });
    expect(hook.result.current.status?.gatewayUrl).toBe('https://new.gw.test');

    await act(/* 晚到的旧响应必须被忽略。 */ async () => {
      first.resolve(buildStatus({ configured: false, gatewayUrl: 'https://stale.gw.test' }));
      await Promise.resolve();
    });
    expect(hook.result.current.status?.gatewayUrl).toBe('https://new.gw.test');
  });

  test('支持生成官方授权链接、填入站点回调、换票清密与手动续期', /* 验证完整 OAuth2 授权与续期前端状态流转。 */ async () => {
    getMock.mockResolvedValue(buildStatus({ appKeyConfigured: true, appSecretConfigured: true }));
    startOAuthMock.mockResolvedValue({
      authorizeUrl: 'https://auth.1688.com/oauth/authorize?client_id=demo&site=1688&state=s1',
      redirectUri: 'https://auth.1688.com/auth/authCode.htm',
      expiresAt: '2027-01-02T12:10:00Z',
    });
    exchangeOAuthMock.mockResolvedValue({
      status: buildStatus({
        appKeyConfigured: true,
        appSecretConfigured: true,
        accessTokenConfigured: true,
        refreshTokenConfigured: true,
        configured: true,
        oauthMemberId: 'member-demo',
        accessTokenExpiresAt: '2027-01-02T22:00:00Z',
        refreshTokenExpiresAt: '2027-02-01T12:00:00Z',
      }),
      accessTokenExpiresAt: '2027-01-02T22:00:00Z',
      refreshTokenExpiresAt: '2027-02-01T12:00:00Z',
      oauthMemberId: 'member-demo',
    });
    refreshOAuthMock.mockResolvedValue({
      status: buildStatus({
        appKeyConfigured: true,
        appSecretConfigured: true,
        accessTokenConfigured: true,
        refreshTokenConfigured: true,
        configured: true,
        oauthMemberId: 'member-demo',
        accessTokenExpiresAt: '2027-01-03T08:00:00Z',
      }),
      accessTokenExpiresAt: '2027-01-03T08:00:00Z',
      refreshTokenExpiresAt: '2027-02-01T12:00:00Z',
      oauthMemberId: 'member-demo',
    });
    // hook 保存 Hook 渲染句柄。
    const hook = renderHook(() => useSourcing1688Settings());
    await waitFor(/* 等待首次加载完成。 */ () => expect(hook.result.current.loading).toBe(false));

    act(/* 填入当前站点回调地址。 */ () => {
      hook.result.current.fillCurrentCallbackUrl();
    });
    expect(hook.result.current.form.oauthRedirectUri).toBe(`${window.location.origin}/api/v1/settings/sourcing/1688/oauth/callback`);

    await act(/* 发起生成官方授权链接。 */ async () => {
      await hook.result.current.startOAuth();
    });
    expect(startOAuthMock).toHaveBeenCalledTimes(1);
    expect(hook.result.current.oauthAuthorizeUrl).toContain('https://auth.1688.com/oauth/authorize');

    await act(/* 空授权码直接提交应被前端拦截。 */ async () => {
      await hook.result.current.exchangeOAuth();
    });
    expect(exchangeOAuthMock).not.toHaveBeenCalled();
    expect(hook.result.current.notice?.type).toBe('error');

    act(/* 输入粘贴的授权码。 */ () => {
      hook.result.current.updateField('oauthCodeOrUrl', 'temp-auth-code');
    });
    await act(/* 提交换票应立即清空授权码与临时授权链接。 */ async () => {
      await hook.result.current.exchangeOAuth();
    });
    expect(exchangeOAuthMock).toHaveBeenCalledWith('temp-auth-code', expect.any(String), expect.anything());
    expect(hook.result.current.form.oauthCodeOrUrl).toBe('');
    expect(hook.result.current.oauthAuthorizeUrl).toBe('');
    expect(hook.result.current.status?.refreshTokenConfigured).toBe(true);
    expect(hook.result.current.status?.oauthMemberId).toBe('member-demo');

    await act(/* 执行手动令牌续期。 */ async () => {
      await hook.result.current.refreshOAuth();
    });
    expect(refreshOAuthMock).toHaveBeenCalledTimes(1);
    expect(hook.result.current.status?.accessTokenExpiresAt).toBe('2027-01-03T08:00:00Z');
    expect(hook.result.current.notice?.type).toBe('success');
  });

  test('挂载时消费 OAuth 回调成功和失败参数并清理 URL', /* 验证 302 回调提示展示与地址栏清理。 */ async () => {
    getMock.mockResolvedValue(buildStatus({ configured: true }));
    window.history.replaceState(null, '', '/app/settings?tab=ai&oauth1688=ok#panel');
    // okHook 保存成功回调场景的 Hook 渲染句柄。
    const okHook = renderHook(() => useSourcing1688Settings());
    await waitFor(/* 等待初始加载完成。 */ () => expect(okHook.result.current.loading).toBe(false));
    expect(okHook.result.current.notice?.type).toBe('success');
    expect(window.location.search).toBe('?tab=ai');
    expect(window.location.hash).toBe('#panel');
    okHook.unmount();

    window.history.replaceState(null, '', '/app/settings?oauth1688=failed&reason=state_invalid');
    // failHook 保存失败回调场景的 Hook 渲染句柄。
    const failHook = renderHook(() => useSourcing1688Settings());
    await waitFor(/* 等待初始加载完成。 */ () => expect(failHook.result.current.loading).toBe(false));
    expect(failHook.result.current.notice?.type).toBe('error');
    expect(window.location.search).toBe('');
  });
});
