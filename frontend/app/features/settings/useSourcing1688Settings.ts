import { useCallback, useEffect, useRef, useState } from 'react';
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
import { isCurrentSettingsRequest, isSettingsAbortError, settingsErrorMessage } from './state';

/** 1688 凭据表单草稿状态；仅在本地提交前短暂持有明文输入，保存成功后立即清空敏感字段。 */
export interface Sourcing1688FormState {
  /** 待写入的新 AppKey；留空表示保留服务端现有值。 */
  appKey: string;
  /** 待写入的新 AppSecret；留空表示保留服务端现有值。 */
  appSecret: string;
  /** 待写入的新 AccessToken；留空表示保留服务端现有值。 */
  accessToken: string;
  /** 可选自定义开放平台网关根地址。 */
  gatewayUrl: string;
  /** 1688 官方 OAuth2 授权回调地址。 */
  oauthRedirectUri: string;
  /** 粘贴的 1688 授权码或完整回调链接（换票成功后立即清空）。 */
  oauthCodeOrUrl: string;
  /** 用于只读连通性验证的 1688 纯数字商品 ID。 */
  testProductId: string;
}

/** 面板顶部反馈消息的统一结构。 */
export interface Sourcing1688Notice {
  /** 消息语义等级。 */
  type: 'success' | 'error';
  /** 面向管理员展示的脱敏中文说明。 */
  text: string;
}

/** useSourcing1688Settings 对外暴露的状态与动作集合。 */
export interface UseSourcing1688SettingsResult {
  /** 服务端返回的脱敏 1688 配置状态；首次加载前为 null。 */
  status: Sourcing1688Status | null;
  /** 当前表单输入草稿。 */
  form: Sourcing1688FormState;
  /** 是否正在读取状态。 */
  loading: boolean;
  /** 读取状态失败时的可读错误文本。 */
  loadError: string;
  /** 是否正在保存或清空凭据。 */
  saving: boolean;
  /** 是否正在执行只读连接测试。 */
  testing: boolean;
  /** 是否正在生成官方 OAuth2 授权链接。 */
  oauthStarting: boolean;
  /** 是否正在用授权码换取令牌。 */
  oauthExchanging: boolean;
  /** 是否正在手动续期访问令牌。 */
  oauthRefreshing: boolean;
  /** 最近生成的官方授权页面地址（不含 AppSecret）。 */
  oauthAuthorizeUrl: string;
  /** 最近一次主动测试或保存后测试返回的脱敏摘要。 */
  testResult: Sourcing1688TestResult | null;
  /** 最近一次操作的结果提示。 */
  notice: Sourcing1688Notice | null;
  /** 更新单个表单字段。 */
  updateField: <K extends keyof Sourcing1688FormState>(field: K, value: Sourcing1688FormState[K]) => void;
  /** 重新加载服务端脱敏配置状态。 */
  reload: () => void;
  /** 保存凭据，按需在保存成功后立即执行只读连接测试。 */
  save: (testAfterSave: boolean) => Promise<void>;
  /** 仅使用当前已保存凭据或临时表单输入执行一次只读连接测试。 */
  runTest: () => Promise<void>;
  /** 生成 1688 官方授权链接（支持在浏览器打开扫码确认）。 */
  startOAuth: () => Promise<void>;
  /** 使用粘贴的授权码或回调链接完成换票并加密落库。 */
  exchangeOAuth: () => Promise<void>;
  /** 使用已保存的 RefreshToken 手动续期 AccessToken。 */
  refreshOAuth: () => Promise<void>;
  /** 将当前站点公网回调地址一键填入表单。 */
  fillCurrentCallbackUrl: () => void;
  /** 清空全部已保存凭据与历史测试状态。 */
  clearCredentials: () => Promise<void>;
}

/** 表单初始空草稿。 */
const INITIAL_FORM: Sourcing1688FormState = {
  appKey: '',
  appSecret: '',
  accessToken: '',
  gatewayUrl: '',
  oauthRedirectUri: '',
  oauthCodeOrUrl: '',
  testProductId: '',
};

/** 将回调重定向的固定原因码转换为面向管理员的中文说明。 */
const formatOAuthCallbackError = (reason: string): string => {
  switch (reason) {
    case 'denied':
      return '你已取消或拒绝 1688 授权。';
    case 'invalid_state':
      return '授权状态无效或已过期，请重新生成授权链接后再试。';
    case 'token_invalid':
      return '授权码无效或已过期，请重新授权。';
    case 'unauthorized':
      return 'AppKey 或 AppSecret 校验失败，请检查开放平台应用配置。';
    case 'rate_limited':
      return '1688 接口触发限流，请稍后再试。';
    case 'unavailable':
      return '服务端未启用 1688 OAuth 授权能力。';
    default:
      return '1688 官方授权换票失败，请重试。';
  }
};

/** 校验可选测试商品 ID 是否为纯数字。 */
const isValidProductId = (value: string): boolean => /^[0-9]+$/.test(value);

/** 独立管理 1688 凭据配置面板的状态、取消保护和敏感输入清理。 */
export const useSourcing1688Settings = (): UseSourcing1688SettingsResult => {
  // status 保存服务端返回的脱敏配置状态。
  const [status, setStatus] = useState<Sourcing1688Status | null>(null);
  // form 保存当前待提交的表单输入草稿。
  const [form, setForm] = useState<Sourcing1688FormState>(INITIAL_FORM);
  // loading 标记配置状态是否正在读取。
  const [loading, setLoading] = useState(false);
  // loadError 记录配置状态加载失败的可读原因。
  const [loadError, setLoadError] = useState('');
  // saving 标记保存或清空请求是否在进行中。
  const [saving, setSaving] = useState(false);
  // testing 标记只读连接测试请求是否在进行中。
  const [testing, setTesting] = useState(false);
  // oauthStarting 标记是否正在生成官方授权链接。
  const [oauthStarting, setOauthStarting] = useState(false);
  // oauthExchanging 标记是否正在执行授权码换票。
  const [oauthExchanging, setOauthExchanging] = useState(false);
  // oauthRefreshing 标记是否正在执行令牌手动续期。
  const [oauthRefreshing, setOauthRefreshing] = useState(false);
  // oauthAuthorizeUrl 保存最近一次生成的可打开授权页地址。
  const [oauthAuthorizeUrl, setOauthAuthorizeUrl] = useState('');
  // testResult 保存最近一次只读连接测试的脱敏结果。
  const [testResult, setTestResult] = useState<Sourcing1688TestResult | null>(null);
  // notice 保存最近一次保存、清空或测试的顶部反馈。
  const [notice, setNotice] = useState<Sourcing1688Notice | null>(null);
  // requestSequence 隔离并发或卸载后的旧状态读取响应。
  const requestSequence = useRef(0);
  // loadController 保存可取消的状态读取请求控制器。
  const loadController = useRef<AbortController | null>(null);
  // actionController 保存可取消的保存/清空/测试请求控制器。
  const actionController = useRef<AbortController | null>(null);
  // actionSequence 隔离连续提交动作与卸载后的过期回调。
  const actionSequence = useRef(0);

  /** updateField 按键名安全更新单个表单字段。 */
  const updateField = useCallback(/* field 为待更新键，value 为新值。 */ <K extends keyof Sourcing1688FormState>(field: K, value: Sourcing1688FormState[K]) => {
    setForm(/* previous 为更新前的表单草稿。 */ previous => ({ ...previous, [field]: value }));
  }, []);

  /** clearSecrets 立即清空内存中的三项明文凭据输入。 */
  const clearSecrets = useCallback(/* 清空表单中的敏感字段，保留网关与测试商品 ID。 */ () => {
    setForm(/* previous 为清理前的表单草稿。 */ previous => ({
      ...previous,
      appKey: '',
      appSecret: '',
      accessToken: '',
    }));
  }, []);

  /** reload 重新读取服务端脱敏状态并同步默认网关地址。 */
  const reload = useCallback(/* 取消上一轮加载并以最新代次读取状态。 */ () => {
    loadController.current?.abort();
    // controller 为本次状态读取的取消控制器。
    const controller = new AbortController();
    loadController.current = controller;
    requestSequence.current += 1;
    // sequence 为本次读取请求代次。
    const sequence = requestSequence.current;
    setLoading(true);
    setLoadError('');
    void getSourcing1688Settings({ signal: controller.signal }).then(/* data 为脱敏状态。 */ data => {
      if (!isCurrentSettingsRequest(requestSequence.current, sequence, controller.signal)) return;
      setStatus(data);
      setForm(/* previous 为现有表单草稿，仅同步服务端返回的网关与回调地址。 */ previous => ({
        ...previous,
        gatewayUrl: data.gatewayUrl,
        oauthRedirectUri: data.oauthRedirectUri,
      }));
    }).catch(/* error 为加载异常；主动取消不进入错误态。 */ (error: unknown) => {
      if (!isCurrentSettingsRequest(requestSequence.current, sequence, controller.signal) || isSettingsAbortError(error)) return;
      setLoadError(settingsErrorMessage(error, '读取 1688 配置状态失败'));
    }).finally(/* 在请求仍属当前代次时关闭加载态。 */ () => {
      if (isCurrentSettingsRequest(requestSequence.current, sequence, controller.signal)) setLoading(false);
    });
  }, []);

  /** save 保存当前凭据草稿；当 testAfterSave 为 true 时由后端在保存成功后立即探测。 */
  const save = useCallback(/* testAfterSave 控制保存后是否立即发起只读连接测试。 */ async (testAfterSave: boolean) => {
    // trimmedProductId 是去掉首尾空白后的测试商品 ID。
    const trimmedProductId = form.testProductId.trim();
    if (testAfterSave && !trimmedProductId) {
      setNotice({ type: 'error', text: '请先填写用于只读验证的 1688 纯数字商品 ID，再点击「保存并测试连接」。' });
      return;
    }
    if (trimmedProductId && !isValidProductId(trimmedProductId)) {
      setNotice({ type: 'error', text: '测试商品 ID 只能包含数字。' });
      return;
    }
    actionController.current?.abort();
    // controller 为本次保存请求的取消控制器。
    const controller = new AbortController();
    actionController.current = controller;
    actionSequence.current += 1;
    // sequence 为本次保存动作代次。
    const sequence = actionSequence.current;
    setSaving(true);
    setNotice(null);
    try {
      // result 为后端返回的更新后脱敏状态与可选测试结果。
      const result = await saveSourcing1688Settings({
        appKey: form.appKey.trim(),
        appSecret: form.appSecret.trim(),
        accessToken: form.accessToken.trim(),
        gatewayUrl: form.gatewayUrl.trim(),
        testProductId: trimmedProductId,
        testAfterSave,
      }, { signal: controller.signal });
      if (!isCurrentSettingsRequest(actionSequence.current, sequence, controller.signal)) return;
      setStatus(result.status);
      setForm(/* previous 为现有草稿，保存后清空敏感明文并同步网关地址。 */ previous => ({
        ...previous,
        appKey: '',
        appSecret: '',
        accessToken: '',
        gatewayUrl: result.status.gatewayUrl,
      }));
      if (result.testResult) {
        setTestResult(result.testResult);
        setNotice(result.testResult.success
          ? { type: 'success', text: '1688 凭据已加密保存，且只读连接测试通过。' }
          : { type: 'error', text: `凭据已保存，但连接测试未通过：${result.testResult.errorMessage || result.testResult.errorKind || '请检查凭据与授权'}` });
      } else {
        setNotice({ type: 'success', text: '1688 凭据已加密保存。' });
      }
    } catch (/* error 为保存失败异常；主动取消或过期回调直接忽略。 */ error) {
      if (!isCurrentSettingsRequest(actionSequence.current, sequence, controller.signal) || isSettingsAbortError(error)) return;
      setNotice({ type: 'error', text: settingsErrorMessage(error, '保存 1688 凭据失败') });
    } finally {
      if (isCurrentSettingsRequest(actionSequence.current, sequence, controller.signal)) setSaving(false);
    }
  }, [form]);

  /** runTest 使用当前已保存凭据（及表单中填写的临时覆盖值）发起一次只读连接测试。 */
  const runTest = useCallback(/* 执行单次只读商品查询测试并刷新脱敏状态。 */ async () => {
    // trimmedProductId 是去掉首尾空白后的测试商品 ID。
    const trimmedProductId = form.testProductId.trim();
    if (!trimmedProductId || !isValidProductId(trimmedProductId)) {
      setNotice({ type: 'error', text: '请先输入有效的 1688 纯数字商品 ID。' });
      return;
    }
    actionController.current?.abort();
    // controller 为本次测试请求的取消控制器。
    const controller = new AbortController();
    actionController.current = controller;
    actionSequence.current += 1;
    // sequence 为本次测试动作代次。
    const sequence = actionSequence.current;
    setTesting(true);
    setNotice(null);
    try {
      // result 为后端返回的只读探测脱敏结果。
      const result = await testSourcing1688Connection({
        productId: trimmedProductId,
        appKey: form.appKey.trim(),
        appSecret: form.appSecret.trim(),
        accessToken: form.accessToken.trim(),
        gatewayUrl: form.gatewayUrl.trim(),
      }, { signal: controller.signal });
      if (!isCurrentSettingsRequest(actionSequence.current, sequence, controller.signal)) return;
      setTestResult(result);
      setNotice(result.success
        ? { type: 'success', text: '1688 只读连接测试通过。' }
        : { type: 'error', text: `连接测试未通过：${result.errorMessage || result.errorKind || '上游返回错误'}` });
      reload();
    } catch (/* error 为测试失败异常；主动取消或过期回调直接忽略。 */ error) {
      if (!isCurrentSettingsRequest(actionSequence.current, sequence, controller.signal) || isSettingsAbortError(error)) return;
      setNotice({ type: 'error', text: settingsErrorMessage(error, '测试 1688 连接失败') });
    } finally {
      if (isCurrentSettingsRequest(actionSequence.current, sequence, controller.signal)) setTesting(false);
    }
  }, [form, reload]);

  /** startOAuth 请求服务端生成绑定一次性 state 的 1688 官方授权页地址。 */
  const startOAuth = useCallback(/* 生成官方授权页地址并在本地展示可点击链接。 */ async () => {
    actionController.current?.abort();
    // controller 为本次发起授权请求的取消控制器。
    const controller = new AbortController();
    actionController.current = controller;
    actionSequence.current += 1;
    // sequence 为本次动作代次。
    const sequence = actionSequence.current;
    setOauthStarting(true);
    setNotice(null);
    try {
      // result 为服务端返回的官方授权地址与绑定回调地址。
      const result = await startSourcing1688OAuth(form.oauthRedirectUri.trim(), { signal: controller.signal });
      if (!isCurrentSettingsRequest(actionSequence.current, sequence, controller.signal)) return;
      setOauthAuthorizeUrl(result.authorizeUrl);
      setForm(/* previous 为现有草稿，同步服务端标准化的回调地址。 */ previous => ({
        ...previous,
        oauthRedirectUri: result.redirectUri,
      }));
      setNotice({ type: 'success', text: '已生成 1688 官方授权链接（10 分钟内有效）。请打开链接扫码确认授权。' });
    } catch (/* error 为发起授权异常；主动取消或过期回调直接忽略。 */ error) {
      if (!isCurrentSettingsRequest(actionSequence.current, sequence, controller.signal) || isSettingsAbortError(error)) return;
      setNotice({ type: 'error', text: settingsErrorMessage(error, '生成 1688 授权链接失败') });
    } finally {
      if (isCurrentSettingsRequest(actionSequence.current, sequence, controller.signal)) setOauthStarting(false);
    }
  }, [form.oauthRedirectUri]);

  /** exchangeOAuth 使用粘贴的授权码或完整回调链接换取令牌并加密保存。 */
  const exchangeOAuth = useCallback(/* 提交授权码或回调链接完成令牌换取并立即清空敏感输入。 */ async () => {
    // trimmedCode 保存去掉首尾空白后的授权码或回调 URL。
    const trimmedCode = form.oauthCodeOrUrl.trim();
    if (!trimmedCode) {
      setNotice({ type: 'error', text: '请先粘贴 1688 授权码或完整回调链接。' });
      return;
    }
    actionController.current?.abort();
    // controller 为本次换票请求的取消控制器。
    const controller = new AbortController();
    actionController.current = controller;
    actionSequence.current += 1;
    // sequence 为本次动作代次。
    const sequence = actionSequence.current;
    setOauthExchanging(true);
    setNotice(null);
    try {
      // result 为服务端返回的换票后脱敏状态。
      const result = await exchangeSourcing1688OAuth(trimmedCode, form.oauthRedirectUri.trim(), { signal: controller.signal });
      if (!isCurrentSettingsRequest(actionSequence.current, sequence, controller.signal)) return;
      setStatus(result.status);
      setOauthAuthorizeUrl('');
      setForm(/* previous 为现有草稿，换票成功后立即清空授权码输入。 */ previous => ({
        ...previous,
        oauthCodeOrUrl: '',
        oauthRedirectUri: result.status.oauthRedirectUri,
      }));
      setNotice({ type: 'success', text: '1688 官方授权成功，AccessToken 与 RefreshToken 已加密保存。' });
    } catch (/* error 为换票异常；主动取消或过期回调直接忽略。 */ error) {
      if (!isCurrentSettingsRequest(actionSequence.current, sequence, controller.signal) || isSettingsAbortError(error)) return;
      setNotice({ type: 'error', text: settingsErrorMessage(error, '1688 授权码换取令牌失败') });
    } finally {
      if (isCurrentSettingsRequest(actionSequence.current, sequence, controller.signal)) setOauthExchanging(false);
    }
  }, [form.oauthCodeOrUrl, form.oauthRedirectUri]);

  /** refreshOAuth 使用已保存的长时 RefreshToken 立即续期访问令牌。 */
  const refreshOAuth = useCallback(/* 向服务端触发一次手动令牌续期并刷新脱敏状态。 */ async () => {
    actionController.current?.abort();
    // controller 为本次续期请求的取消控制器。
    const controller = new AbortController();
    actionController.current = controller;
    actionSequence.current += 1;
    // sequence 为本次动作代次。
    const sequence = actionSequence.current;
    setOauthRefreshing(true);
    setNotice(null);
    try {
      // result 为续期后的最新脱敏状态。
      const result = await refreshSourcing1688OAuth({ signal: controller.signal });
      if (!isCurrentSettingsRequest(actionSequence.current, sequence, controller.signal)) return;
      setStatus(result.status);
      setNotice({ type: 'success', text: '1688 AccessToken 已成功续期。' });
    } catch (/* error 为续期异常；主动取消或过期回调直接忽略。 */ error) {
      if (!isCurrentSettingsRequest(actionSequence.current, sequence, controller.signal) || isSettingsAbortError(error)) return;
      setNotice({ type: 'error', text: settingsErrorMessage(error, '1688 令牌续期失败') });
    } finally {
      if (isCurrentSettingsRequest(actionSequence.current, sequence, controller.signal)) setOauthRefreshing(false);
    }
  }, []);

  /** fillCurrentCallbackUrl 将当前浏览器站点的 OAuth 回调地址填入输入框。 */
  const fillCurrentCallbackUrl = useCallback(/* 构造当前站点的 1688 OAuth 回调 URL。 */ () => {
    if (typeof window === 'undefined' || !window.location?.origin) return;
    // callbackUrl 为当前站点的 1688 回调地址。
    const callbackUrl = `${window.location.origin}/api/v1/settings/sourcing/1688/oauth/callback`;
    setForm(/* previous 为更新前的表单草稿。 */ previous => ({
      ...previous,
      oauthRedirectUri: callbackUrl,
    }));
  }, []);

  /** clearCredentials 清空服务端全部已保存的 1688 凭据及测试状态。 */
  const clearCredentials = useCallback(/* 向服务端提交 clear=true 并清空本地敏感草稿。 */ async () => {
    actionController.current?.abort();
    // controller 为本次清空请求的取消控制器。
    const controller = new AbortController();
    actionController.current = controller;
    actionSequence.current += 1;
    // sequence 为本次清空动作代次。
    const sequence = actionSequence.current;
    setSaving(true);
    setNotice(null);
    try {
      // result 为清空后的最新脱敏状态。
      const result = await saveSourcing1688Settings({ clear: true }, { signal: controller.signal });
      if (!isCurrentSettingsRequest(actionSequence.current, sequence, controller.signal)) return;
      setStatus(result.status);
      setTestResult(null);
      setOauthAuthorizeUrl('');
      clearSecrets();
      setForm(/* previous 为清空后的表单草稿，恢复服务端默认网关与回调地址。 */ previous => ({
        ...previous,
        oauthCodeOrUrl: '',
        gatewayUrl: result.status.gatewayUrl,
        oauthRedirectUri: result.status.oauthRedirectUri,
      }));
      setNotice({ type: 'success', text: '已清除全部 1688 凭据与测试记录。' });
    } catch (/* error 为清空失败异常；主动取消或过期回调直接忽略。 */ error) {
      if (!isCurrentSettingsRequest(actionSequence.current, sequence, controller.signal) || isSettingsAbortError(error)) return;
      setNotice({ type: 'error', text: settingsErrorMessage(error, '清除 1688 凭据失败') });
    } finally {
      if (isCurrentSettingsRequest(actionSequence.current, sequence, controller.signal)) setSaving(false);
    }
  }, [clearSecrets]);

  // 挂载时自动读取脱敏配置状态，并消费来自官方 OAuth 回调重定向的提示参数。
  useEffect(/* 消费回调提示参数后拉取最新脱敏状态并在卸载时取消在途请求。 */ () => {
    if (typeof window !== 'undefined' && window.location?.search) {
      // params 保存当前 URL 查询参数。
      const params = new URLSearchParams(window.location.search);
      // oauthState 表示官方回调跳转带回的结果标记。
      const oauthState = params.get('oauth1688');
      if (oauthState === 'ok' || oauthState === 'failed') {
        if (oauthState === 'ok') {
          setNotice({ type: 'success', text: '1688 官方扫码授权完成，令牌已加密保存。' });
        } else {
          setNotice({ type: 'error', text: formatOAuthCallbackError(params.get('reason') ?? '') });
        }
        params.delete('oauth1688');
        params.delete('reason');
        // cleanQuery 保存移除回调提示后的剩余查询串。
        const cleanQuery = params.toString();
        // nextUrl 保存清理后的当前页面地址。
        const nextUrl = `${window.location.pathname}${cleanQuery ? `?${cleanQuery}` : ''}${window.location.hash}`;
        window.history.replaceState(null, '', nextUrl);
      }
    }
    reload();
    return /* 组件卸载时终止全部未完成请求。 */ () => {
      requestSequence.current += 1;
      actionSequence.current += 1;
      loadController.current?.abort();
      loadController.current = null;
      actionController.current?.abort();
      actionController.current = null;
    };
  }, [reload]);

  return {
    status,
    form,
    loading,
    loadError,
    saving,
    testing,
    oauthStarting,
    oauthExchanging,
    oauthRefreshing,
    oauthAuthorizeUrl,
    testResult,
    notice,
    updateField,
    reload,
    save,
    runTest,
    startOAuth,
    exchangeOAuth,
    refreshOAuth,
    fillCurrentCallbackUrl,
    clearCredentials,
  };
};
