import { ExternalLink, Eye, EyeOff, KeyRound, Link2, RefreshCw, Save, Trash2, Zap } from 'lucide-react';
import React from 'react';
import { useSourcing1688Settings } from '../useSourcing1688Settings';

/** 将以分为单位的价格格式化为人民币元文本。 */
const formatPriceYuan = (priceCents: number): string => (priceCents > 0 ? `¥${(priceCents / 100).toFixed(2)}` : '未返回');

/** 格式化服务端返回的 RFC3339 过期时间为可读的本地时间文本。 */
const formatExpiryTime = (value: string): string => {
  if (!value) {
    return '未记录';
  }
  // parsed 保存解析后的过期时间对象；无效格式时回退展示原始字符串。
  const parsed = new Date(value);
  return Number.isNaN(parsed.getTime()) ? value : parsed.toLocaleString('zh-CN', { hour12: false });
};

/** 格式化最近测试状态标签文本与配色。 */
const statusBadge = (configured: boolean, lastTestStatus: '' | 'ok' | 'failed'): {
  /** 标签显示的中文状态文案。 */
  label: string;
  /** 标签对应的样式类名。 */
  className: string;
} => {
  if (!configured) {
    return { label: '未配置凭据', className: 'bg-gray-100 text-gray-600' };
  }
  if (lastTestStatus === 'ok') {
    return { label: '最近验证通过', className: 'bg-emerald-50 text-emerald-700 border border-emerald-200' };
  }
  if (lastTestStatus === 'failed') {
    return { label: '最近验证失败', className: 'bg-red-50 text-red-700 border border-red-200' };
  }
  return { label: '已配置待验证', className: 'bg-amber-50 text-amber-700 border border-amber-200' };
};

/** Sourcing1688Panel 提供 1688 官方开放平台凭据加密录入、脱敏状态展示与只读连接测试入口。 */
export const Sourcing1688Panel: React.FC = () => {
  // panel 提供 1688 独立状态、表单草稿及保存/测试/清除动作。
  const panel = useSourcing1688Settings();
  // showAppSecret 控制 AppSecret 输入框是否临时明文显示。
  const [showAppSecret, setShowAppSecret] = React.useState(false);
  // showAccessToken 控制 AccessToken 输入框是否临时明文显示。
  const [showAccessToken, setShowAccessToken] = React.useState(false);
  // status 表示当前加载到的服务端脱敏状态。
  const status = panel.status;
  // badge 表示面板右上角展示的配置/验证状态徽章。
  const badge = statusBadge(Boolean(status?.configured), status?.lastTestStatus ?? '');
  // busy 表示任意异步保存、测试、OAuth 授权或续期动作正在执行。
  const busy = panel.saving || panel.testing || panel.oauthStarting || panel.oauthExchanging || panel.oauthRefreshing;
  // hasAnyCredential 表示服务端是否已保存任意一项 1688 凭据。
  const hasAnyCredential = Boolean(
    status?.appKeyConfigured
      || status?.appSecretConfigured
      || status?.accessTokenConfigured
      || status?.refreshTokenConfigured,
  );
  // canStartOAuth 表示是否具备生成官方授权链接所需的 AppKey 与 AppSecret。
  const canStartOAuth = Boolean(status?.appKeyConfigured && status?.appSecretConfigured);

  return (
    <section className="space-y-4">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <h3 className="text-lg font-extrabold text-gray-800 flex items-center gap-2">
          <div className="p-1.5 rounded-lg bg-orange-500 text-white">
            <Link2 className="w-4 h-4" />
          </div>
          1688 官方开放平台连接
        </h3>
        <span className={`px-2.5 py-1 rounded-full text-xs font-bold ${badge.className}`}>{badge.label}</span>
      </div>

      <div className="ios-card rounded-xl p-6 bg-white space-y-5">
        <p className="text-xs leading-5 text-gray-500">
          仅接入 1688 官方开放平台只读商品查询接口，凭据使用服务端密钥加密存库，页面与日志永不回显明文。保存时留空的凭据项会保留服务端原值。
        </p>

        {panel.loadError && (
          <div role="alert" className="flex items-center justify-between gap-3 rounded-xl border border-red-100 bg-red-50 px-3 py-2.5 text-xs text-red-700">
            <span>{panel.loadError}</span>
            <button type="button" onClick={panel.reload} className="font-bold underline">重试</button>
          </div>
        )}

        {status && (
          <div className="space-y-2 text-xs">
            <div className="grid grid-cols-2 sm:grid-cols-4 gap-2">
              <div className="rounded-lg bg-gray-50 px-3 py-2">
                <span className="text-gray-500">AppKey：</span>
                <span className="font-bold text-gray-800">{status.appKeyConfigured ? '已配置' : '未配置'}</span>
              </div>
              <div className="rounded-lg bg-gray-50 px-3 py-2">
                <span className="text-gray-500">AppSecret：</span>
                <span className="font-bold text-gray-800">{status.appSecretConfigured ? '已配置' : '未配置'}</span>
              </div>
              <div className="rounded-lg bg-gray-50 px-3 py-2">
                <span className="text-gray-500">AccessToken：</span>
                <span className="font-bold text-gray-800">{status.accessTokenConfigured ? '已配置' : '未配置'}</span>
              </div>
              <div className="rounded-lg bg-gray-50 px-3 py-2">
                <span className="text-gray-500">RefreshToken：</span>
                <span className="font-bold text-gray-800">{status.refreshTokenConfigured ? '已配置' : '未配置'}</span>
              </div>
            </div>
            {(status.oauthMemberId || status.accessTokenExpiresAt || status.refreshTokenExpiresAt) && (
              <div className="rounded-lg bg-orange-50/70 border border-orange-100 px-3 py-2 text-orange-900 flex flex-wrap gap-x-4 gap-y-1">
                {status.oauthMemberId && (
                  <span>授权会员：<span className="font-mono font-bold">{status.oauthMemberId}</span></span>
                )}
                {status.accessTokenExpiresAt && (
                  <span>AccessToken 过期：{formatExpiryTime(status.accessTokenExpiresAt)}</span>
                )}
                {status.refreshTokenExpiresAt && (
                  <span>RefreshToken 过期：{formatExpiryTime(status.refreshTokenExpiresAt)}</span>
                )}
              </div>
            )}
          </div>
        )}

        <div className="space-y-2">
          <label htmlFor="sourcing-1688-app-key" className="block text-sm font-bold text-gray-800">AppKey</label>
          <input
            id="sourcing-1688-app-key"
            type="text"
            value={panel.form.appKey}
            onChange={/* 更新 AppKey 草稿。 */ event => panel.updateField('appKey', event.target.value)}
            className="w-full ios-input px-4 py-3 rounded-xl font-mono text-sm"
            autoComplete="off"
            placeholder={status?.appKeyConfigured ? '已配置，如需替换请输入新 AppKey' : '请输入 1688 开放平台 AppKey'}
          />
        </div>

        <div className="space-y-2">
          <label htmlFor="sourcing-1688-app-secret" className="block text-sm font-bold text-gray-800">AppSecret</label>
          <div className="relative">
            <input
              id="sourcing-1688-app-secret"
              type={showAppSecret ? 'text' : 'password'}
              value={panel.form.appSecret}
              onChange={/* 更新 AppSecret 草稿。 */ event => panel.updateField('appSecret', event.target.value)}
              className="w-full ios-input px-4 py-3 pr-12 rounded-xl font-mono text-sm"
              autoComplete="off"
              placeholder={status?.appSecretConfigured ? '已配置，如需替换请输入新 AppSecret' : '请输入 1688 开放平台 AppSecret'}
            />
            <button
              type="button"
              onClick={/* 切换 AppSecret 临时显隐。 */ () => setShowAppSecret(/* current 为当前显隐状态。 */ current => !current)}
              className="absolute right-3 top-1/2 -translate-y-1/2 p-2 text-gray-400 hover:text-gray-600"
              aria-label={showAppSecret ? '隐藏 AppSecret' : '显示 AppSecret'}
            >
              {showAppSecret ? <EyeOff className="w-4 h-4" /> : <Eye className="w-4 h-4" />}
            </button>
          </div>
        </div>

        <div className="rounded-xl border border-orange-100 bg-orange-50/40 p-4 space-y-3">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <div className="text-sm font-bold text-gray-800 flex items-center gap-1.5">
              <KeyRound className="w-4 h-4 text-orange-500" />
              官方扫码 / OAuth 授权（推荐）
            </div>
            <button
              type="button"
              disabled={busy || !status?.refreshTokenConfigured}
              onClick={/* 使用已保存的 RefreshToken 手动续期访问令牌。 */ () => void panel.refreshOAuth()}
              className="px-3 py-1.5 rounded-lg bg-white border border-orange-200 hover:bg-orange-50 text-orange-700 text-xs font-bold flex items-center gap-1.5 disabled:opacity-40"
            >
              <RefreshCw className={`w-3.5 h-3.5 ${panel.oauthRefreshing ? 'animate-spin' : ''}`} />
              {panel.oauthRefreshing ? '续期中...' : '立即续期令牌'}
            </button>
          </div>
          <p className="text-xs leading-5 text-gray-600">
            先在下方保存 AppKey 与 AppSecret，再生成 1688 官方授权链接并打开扫码确认；完成后可由回调自动入库，或粘贴授权页返回的 code / 完整回调链接换取令牌并开启自动续期。
          </p>

          <div className="space-y-1.5">
            <div className="flex items-center justify-between gap-2">
              <label htmlFor="sourcing-1688-oauth-redirect" className="block text-xs font-bold text-gray-700">回调地址（可选）</label>
              <button
                type="button"
                disabled={busy}
                onClick={/* 将当前站点的 OAuth 回调地址一键填入表单。 */ () => panel.fillCurrentCallbackUrl()}
                className="text-xs font-bold text-orange-600 hover:text-orange-700 underline disabled:opacity-40"
              >
                填入当前站点回调
              </button>
            </div>
            <input
              id="sourcing-1688-oauth-redirect"
              type="url"
              value={panel.form.oauthRedirectUri}
              onChange={/* 更新 OAuth 回调地址草稿。 */ event => panel.updateField('oauthRedirectUri', event.target.value)}
              className="w-full ios-input px-3 py-2.5 rounded-xl text-xs font-mono bg-white"
              autoComplete="off"
              placeholder="留空默认使用 https://auth.1688.com/auth/authCode.htm"
            />
          </div>

          <div className="flex flex-wrap items-center gap-2">
            <button
              type="button"
              disabled={busy || !canStartOAuth}
              onClick={/* 向服务端申请绑定一次性 state 的官方授权链接。 */ () => void panel.startOAuth()}
              className="px-3.5 py-2 rounded-xl bg-orange-500 hover:bg-orange-600 text-white text-xs font-bold flex items-center gap-1.5 disabled:opacity-40"
            >
              <Link2 className={`w-3.5 h-3.5 ${panel.oauthStarting ? 'animate-pulse' : ''}`} />
              {panel.oauthStarting ? '生成中...' : '生成官方授权链接'}
            </button>
            {!canStartOAuth && (
              <span className="text-xs text-gray-500">需先保存 AppKey 与 AppSecret</span>
            )}
          </div>

          {panel.oauthAuthorizeUrl && (
            <div className="rounded-lg bg-white border border-orange-200 px-3 py-2 text-xs space-y-1">
              <div className="text-gray-600">请在浏览器新标签页打开以下 1688 官方链接完成扫码授权：</div>
              <a
                href={panel.oauthAuthorizeUrl}
                target="_blank"
                rel="noopener noreferrer"
                className="inline-flex items-center gap-1 font-mono font-bold text-orange-600 hover:text-orange-700 underline break-all"
              >
                <ExternalLink className="w-3.5 h-3.5 shrink-0" />
                打开 1688 官方扫码授权页
              </a>
            </div>
          )}

          <div className="space-y-1.5 pt-1">
            <label htmlFor="sourcing-1688-oauth-code" className="block text-xs font-bold text-gray-700">粘贴授权码（code）或完整回调链接</label>
            <div className="flex flex-col sm:flex-row gap-2">
              <input
                id="sourcing-1688-oauth-code"
                type="password"
                value={panel.form.oauthCodeOrUrl}
                onChange={/* 更新待换票的授权码或回调 URL 草稿。 */ event => panel.updateField('oauthCodeOrUrl', event.target.value)}
                className="flex-1 ios-input px-3 py-2.5 rounded-xl text-xs font-mono bg-white"
                autoComplete="off"
                placeholder="例如：xxx-code 或 https://auth.1688.com/auth/authCode.htm?code=..."
              />
              <button
                type="button"
                disabled={busy || !panel.form.oauthCodeOrUrl.trim()}
                onClick={/* 提交授权码或回调 URL 向服务端换取并加密保存令牌。 */ () => void panel.exchangeOAuth()}
                className="px-3.5 py-2 rounded-xl bg-gray-800 hover:bg-gray-900 text-white text-xs font-bold shrink-0 disabled:opacity-40"
              >
                {panel.oauthExchanging ? '换票中...' : '提交换取令牌'}
              </button>
            </div>
          </div>
        </div>

        <div className="space-y-2">
          <label htmlFor="sourcing-1688-access-token" className="block text-sm font-bold text-gray-800">手动 AccessToken（备用）</label>
          <div className="relative">
            <input
              id="sourcing-1688-access-token"
              type={showAccessToken ? 'text' : 'password'}
              value={panel.form.accessToken}
              onChange={/* 更新 AccessToken 草稿。 */ event => panel.updateField('accessToken', event.target.value)}
              className="w-full ios-input px-4 py-3 pr-12 rounded-xl font-mono text-sm"
              autoComplete="off"
              placeholder={status?.accessTokenConfigured ? '已配置，如需手动替换请输入新 AccessToken' : '可选：直接填写已授权的 AccessToken'}
            />
            <button
              type="button"
              onClick={/* 切换 AccessToken 临时显隐。 */ () => setShowAccessToken(/* current 为当前显隐状态。 */ current => !current)}
              className="absolute right-3 top-1/2 -translate-y-1/2 p-2 text-gray-400 hover:text-gray-600"
              aria-label={showAccessToken ? '隐藏 AccessToken' : '显示 AccessToken'}
            >
              {showAccessToken ? <EyeOff className="w-4 h-4" /> : <Eye className="w-4 h-4" />}
            </button>
          </div>
        </div>

        <div className="grid grid-cols-1 sm:grid-cols-2 gap-4">
          <div className="space-y-2">
            <label htmlFor="sourcing-1688-gateway-url" className="block text-sm font-bold text-gray-800">网关地址（可选）</label>
            <input
              id="sourcing-1688-gateway-url"
              type="url"
              value={panel.form.gatewayUrl}
              onChange={/* 更新开放平台网关根地址草稿。 */ event => panel.updateField('gatewayUrl', event.target.value)}
              className="w-full ios-input px-4 py-3 rounded-xl text-sm"
              placeholder="https://gw.open.1688.com"
            />
          </div>
          <div className="space-y-2">
            <label htmlFor="sourcing-1688-product-id" className="block text-sm font-bold text-gray-800">测试商品 ID（纯数字）</label>
            <input
              id="sourcing-1688-product-id"
              type="text"
              inputMode="numeric"
              value={panel.form.testProductId}
              onChange={/* 更新用于只读验证的 1688 商品 ID。 */ event => panel.updateField('testProductId', event.target.value)}
              className="w-full ios-input px-4 py-3 rounded-xl font-mono text-sm"
              placeholder="用于只读验证的 1688 商品 ID"
            />
          </div>
        </div>

        {panel.notice && (
          <div
            role={panel.notice.type === 'error' ? 'alert' : 'status'}
            className={`rounded-xl px-3 py-2.5 text-xs font-medium ${panel.notice.type === 'success' ? 'bg-emerald-50 text-emerald-700 border border-emerald-100' : 'bg-red-50 text-red-700 border border-red-100'}`}
          >
            {panel.notice.text}
          </div>
        )}

        {panel.testResult && (
          <div className={`rounded-xl p-3 text-xs space-y-1 border ${panel.testResult.success ? 'bg-emerald-50/70 border-emerald-200 text-emerald-900' : 'bg-red-50/70 border-red-200 text-red-900'}`}>
            <div className="font-bold">
              {panel.testResult.success ? '只读商品查询成功' : `只读商品查询失败${panel.testResult.errorKind ? `（${panel.testResult.errorKind}）` : ''}`}
            </div>
            {panel.testResult.success ? (
              <div className="space-y-0.5 text-emerald-800">
                <div>商品标题：{panel.testResult.title || '未返回'}</div>
                <div>参考单价：{formatPriceYuan(panel.testResult.priceCents)} · 规格数：{panel.testResult.skuCount} · 起批量：{panel.testResult.moq || 0}</div>
              </div>
            ) : (
              <div className="text-red-800">
                {panel.testResult.errorMessage || '请检查 AppKey、AppSecret、AccessToken 及接口权限'}
              </div>
            )}
          </div>
        )}

        {!panel.testResult && status?.lastTestedAt && (
          <div className="rounded-xl bg-gray-50 px-3 py-2 text-xs text-gray-600 space-y-0.5">
            <div>最近验证时间：{status.lastTestedAt}</div>
            {status.lastTestMessage && <div>结果说明：{status.lastTestMessage}</div>}
            {status.lastTestErrorKind && <div>错误分类：{status.lastTestErrorKind}</div>}
          </div>
        )}

        <div className="flex flex-wrap gap-2 pt-1">
          <button
            type="button"
            disabled={busy}
            onClick={/* 保存当前输入并在成功后立即发起一次只读连接测试。 */ () => void panel.save(true)}
            className="px-4 py-2.5 rounded-xl bg-brand text-white text-sm font-bold flex items-center gap-2 disabled:opacity-50"
          >
            <Zap className={`w-4 h-4 ${panel.saving || panel.testing ? 'animate-pulse' : ''}`} />
            {panel.saving ? '处理中...' : '保存并测试连接'}
          </button>
          <button
            type="button"
            disabled={busy}
            onClick={/* 仅加密保存当前凭据输入。 */ () => void panel.save(false)}
            className="px-4 py-2.5 rounded-xl bg-gray-100 hover:bg-gray-200 text-gray-800 text-sm font-bold flex items-center gap-2 disabled:opacity-50"
          >
            <Save className="w-4 h-4" />
            仅保存
          </button>
          <button
            type="button"
            disabled={busy}
            onClick={/* 使用当前凭据执行单次只读探测。 */ () => void panel.runTest()}
            className="px-4 py-2.5 rounded-xl bg-gray-100 hover:bg-gray-200 text-gray-800 text-sm font-bold flex items-center gap-2 disabled:opacity-50"
          >
            <RefreshCw className={`w-4 h-4 ${panel.testing ? 'animate-spin' : ''}`} />
            {panel.testing ? '测试中...' : '测试连接'}
          </button>
          <button
            type="button"
            disabled={busy || !hasAnyCredential}
            onClick={/* 清空服务端全部 1688 凭据与历史验证状态。 */ () => void panel.clearCredentials()}
            className="px-4 py-2.5 rounded-xl bg-red-50 hover:bg-red-100 text-red-700 text-sm font-bold flex items-center gap-2 disabled:opacity-40"
          >
            <Trash2 className="w-4 h-4" />
            清除凭据
          </button>
        </div>
      </div>
    </section>
  );
};
