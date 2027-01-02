import {
Check,
ChevronDown,
Database,
Eye,EyeOff,
LockKeyhole,
RefreshCw,
Save,
ShieldCheck,
Sparkles,
UserRound,
Zap
} from 'lucide-react';
import React from 'react';
import { DEFAULT_AI_API_URL,LOG_LEVELS } from '../constants';
import { useNotificationSoundPreference } from '../../../../shared/browser/notificationSound';
import { useSettings } from '../hooks';
import { PageHeader } from '../../../../shared/ui/PageHeader';
import { AIUsagePanel } from '../components/AIUsagePanel';
import { Sourcing1688Panel } from '../components/Sourcing1688Panel';
import { aiPriceMicrosToYuan, yuanToAIPriceMicros } from '../state';

// Settings 展示系统配置、AI 模型和登录凭据编辑页面。
const Settings: React.FC = () => {
  // featureState 是 Settings Hook 提供的状态与动作集合。
  const {
    settings, loading, loadError, saving, saveError, aiModels, modelsLoading, modelError, modelDropdownOpen,
    showApiKey, showCaptchaSecret, showCurrentPassword, showNewPassword, credentialsSaving, credentialsMessage,
    credentials, modelPickerRef, loadSettings, loadAIModels, testConnection, connectionTestLoading,
    connectionTestMessage, handleSave, handleCredentialsSave,
    setSettings, setModelDropdownOpen, setShowApiKey, setShowCaptchaSecret, setShowCurrentPassword,
    setShowNewPassword, setCredentials,
  } = useSettings();
  // notificationSound 保存当前浏览器的新消息提示音偏好，仅存于本机浏览器，不随系统配置保存。
  const notificationSound = useNotificationSoundPreference();
  // promptPriceInput 是输入单价的原始文本，保留用户正在输入的小数形态，避免换算打断输入。
  const [promptPriceInput, setPromptPriceInput] = React.useState('');
  // completionPriceInput 是输出单价的原始文本，与 promptPriceInput 同理。
  const [completionPriceInput, setCompletionPriceInput] = React.useState('');
  // lastSyncedPromptPrice 记录上一次已同步到输入框的输入单价微元值，用于识别服务端数据变化。
  const lastSyncedPromptPrice = React.useRef<number | undefined>(undefined);
  // lastSyncedCompletionPrice 记录上一次已同步到输入框的输出单价微元值。
  const lastSyncedCompletionPrice = React.useRef<number | undefined>(undefined);

  React.useEffect(/* 当前回调在服务端单价变化时把它回填到输入框。 */ () => {
    // promptMicros、completionMicros 是服务端当前返回的单价微元值；未配置时为 0 或 undefined。
    const promptMicros = settings?.ai_prompt_price_micros_per_million;
    const completionMicros = settings?.ai_completion_price_micros_per_million;
    // 仅当服务端值与上次同步不同时才回填输入框，避免覆盖用户正在进行的输入。
    if (promptMicros !== lastSyncedPromptPrice.current) {
      lastSyncedPromptPrice.current = promptMicros;
      setPromptPriceInput(aiPriceMicrosToYuan(promptMicros));
    }
    if (completionMicros !== lastSyncedCompletionPrice.current) {
      lastSyncedCompletionPrice.current = completionMicros;
      setCompletionPriceInput(aiPriceMicrosToYuan(completionMicros));
    }
  }, [settings?.ai_prompt_price_micros_per_million, settings?.ai_completion_price_micros_per_million]);

  // handlePromptPriceChange 把用户输入的输入单价换算为微元并写入设置草稿，同时保留原始输入文本。
  const handlePromptPriceChange = (input: string) => {
    setPromptPriceInput(input);
    // micros 是换算后的微元整数，0 表示未配置。
    const micros = yuanToAIPriceMicros(input);
    lastSyncedPromptPrice.current = micros;
    setSettings(/* previous 是编辑前的设置草稿，仅替换本次输入对应的输入单价字段。 */ previous => (previous ? { ...previous, ai_prompt_price_micros_per_million: micros } : previous));
  };

  // handleCompletionPriceChange 把用户输入的输出单价换算为微元并写入设置草稿，同时保留原始输入文本。
  const handleCompletionPriceChange = (input: string) => {
    setCompletionPriceInput(input);
    // micros 是换算后的微元整数，0 表示未配置。
    const micros = yuanToAIPriceMicros(input);
    lastSyncedCompletionPrice.current = micros;
    setSettings(/* previous 是编辑前的设置草稿，仅替换本次输入对应的输出单价字段。 */ previous => (previous ? { ...previous, ai_completion_price_micros_per_million: micros } : previous));
  };

  if (!settings) {
    return (
      <div className="p-8 text-center text-gray-400 space-y-3">
        {loadError || (loading ? '加载配置中...' : '暂无配置')}
        {!loading && loadError && (
          <div>
            <button type="button" className="ios-btn-primary px-4 py-2 rounded-xl" onClick={loadSettings}>重新加载</button>
          </div>
        )}
      </div>
    );
  }

  // currentModel 是当前配置中的模型名称。
  const currentModel = settings.ai_model || '';
  // visibleAIModels 是模型下拉框当前展示的候选列表。
  const visibleAIModels = aiModels;

  return (
    <div className="min-w-0 space-y-8 animate-fade-in">
      <PageHeader title="系统设置" description="配置全局自动化规则与系统参数">
        <button
          onClick={loadSettings}
          className="px-4 py-2 bg-gray-100 hover:bg-gray-200 rounded-xl font-bold text-gray-700 flex items-center gap-2 transition-colors"
        >
          <RefreshCw className="w-4 h-4" />
          刷新
        </button>
      </PageHeader>

      {saveError && (
        <div className="flex items-center justify-between gap-3 rounded-xl border border-red-100 bg-red-50 px-4 py-3 text-sm text-red-700">
          <span>{saveError}</span>
          <button type="button" className="font-bold underline" onClick={/* 当前回调处理用户交互或异步状态变化。 */ () => void handleSave()}>重试保存</button>
        </div>
      )}

      <div className="grid grid-cols-1 lg:grid-cols-2 gap-8">
        {/* Left Column */}
        <div className="space-y-8">
          {/* Basic Settings */}
          <section className="space-y-4">
            <h3 className="text-lg font-extrabold text-gray-800 flex items-center gap-2">
                <div className="p-1.5 rounded-lg bg-gray-100 text-gray-600">
                    <Database className="w-4 h-4" />
                </div>
                基础设置
            </h3>

            <div className="ios-card rounded-xl p-6 bg-white space-y-4">
              <div className="grid grid-cols-1 sm:grid-cols-2 gap-4">
                <div className="space-y-3">
                  <label className="block text-sm font-bold text-gray-800">日志输出等级</label>
                  <select
                    value={settings.log_level || 'info'}
                    onChange={/* 当前回调处理用户交互或异步状态变化。 */ event => setSettings({ ...settings, log_level: event.target.value })}
                    className="w-full ios-input px-4 py-3 rounded-xl"
                  >
                    {LOG_LEVELS.map(/* 当前回调处理集合中的单个元素。 */ level => (
                      <option key={level.value} value={level.value}>{level.label}</option>
                    ))}
                  </select>
                  <p className="text-xs text-gray-500">等级越低输出越详细，Debug 适合排查问题</p>
                </div>
                <div className="space-y-3">
                  <label className="block text-sm font-bold text-gray-800">日志输出格式</label>
                  <select
                    value={settings.log_format || 'text'}
                    onChange={/* 当前回调处理用户交互或异步状态变化。 */ event => setSettings({ ...settings, log_format: event.target.value })}
                    className="w-full ios-input px-4 py-3 rounded-xl"
                  >
                    <option value="text">Text</option>
                    <option value="json">JSON</option>
                  </select>
                  <p className="text-xs text-gray-500">JSON 适合接入集中式日志系统，保存后需重启服务生效</p>
                </div>
              </div>

              <div className="space-y-3">
                <label className="block text-sm font-bold text-gray-800">续期日志保留天数</label>
                <input
                  type="number"
                  value={settings.renewal_log_retention_days ?? 10}
                  onChange={/* 当前回调处理用户交互或异步状态变化。 */ (e) => setSettings({ ...settings, renewal_log_retention_days: parseInt(e.target.value) || 0 })}
                  className="w-full ios-input px-4 py-3 rounded-xl"
                  min="0"
                  max="365"
                />
                <p className="text-xs text-gray-500">0 表示不自动清理续期日志</p>
              </div>

              <label className="flex items-start gap-3 rounded-xl border border-gray-200 bg-gray-50 p-4 cursor-pointer">
                <input type="checkbox" className="mt-1" aria-label="新消息提示音" checked={notificationSound.enabled} onChange={/* 当前回调写入本机提示音偏好，开启时试听。 */ event => notificationSound.setEnabled(event.target.checked)} />
                <span>
                  <span className="block text-sm font-bold text-gray-800">新消息浏览器通知提示音</span>
                  <span className="mt-1 block text-xs leading-5 text-gray-500">收到买家新消息并弹出浏览器通知时播放默认提示音。仅对当前浏览器生效，需要先在在线聊天页开启浏览器提醒；浏览器可能要求页面至少交互过一次才允许发声。</span>
                </span>
              </label>

              <label className="flex items-start gap-3 rounded-xl border border-amber-200 bg-amber-50 p-4 cursor-pointer">
                <input type="checkbox" className="mt-1" checked={settings.outbound_http_public_only || false} onChange={/* 当前回调处理用户交互或异步状态变化。 */ event => setSettings({ ...settings, outbound_http_public_only: event.target.checked })} />
                <span>
                  <span className="block text-sm font-bold text-amber-900">限制用户配置的 HTTP 出站请求只能访问公网</span>
                  <span className="mt-1 block text-xs leading-5 text-amber-800">开启后会同时约束 API 发货、AI、HTTP 通知、远程图片和远程滑块服务；保存后立即生效，可能使内网服务不可用。</span>
                </span>
              </label>
            </div>
          </section>

          {/* AI Configuration */}
          <section className="space-y-4">
            <h3 className="text-lg font-extrabold text-gray-800 flex items-center gap-2">
                <div className="p-1.5 rounded-lg bg-brand text-white">
                    <Sparkles className="w-4 h-4" />
                </div>
                AI 智能回复配置
            </h3>

            <div className="ios-card rounded-xl p-6 bg-white space-y-6">
              <div className="space-y-3">
                <label className="block text-sm font-bold text-gray-800">API 地址</label>
                <input
                  type="text"
                  value={settings.ai_api_url || DEFAULT_AI_API_URL}
                  onChange={/* 当前回调处理用户交互或异步状态变化。 */ e => setSettings({...settings, ai_api_url: e.target.value})}
                  className="w-full ios-input px-4 py-3 rounded-xl text-sm"
                  placeholder="https://api.openai.com/v1"
                />
                <p className="text-xs text-gray-500">无需补全 /chat/completions</p>
              </div>

              <div className="space-y-3">
                <label className="block text-sm font-bold text-gray-800">API Key</label>
                <div className="relative">
                  <input
                    type={showApiKey ? 'text' : 'password'}
                    value={settings.ai_api_key || ''}
                    onChange={/* 当前回调处理用户交互或异步状态变化。 */ e => setSettings({...settings, ai_api_key: e.target.value})}
                    className="w-full ios-input px-4 py-3 pr-12 rounded-xl font-mono text-sm"
                    placeholder={settings.ai_api_key_configured ? '已配置，如需替换请输入新密钥' : 'sk-...'}
                  />
                  <button
                    type="button"
                    onClick={/* 当前回调处理用户交互或异步状态变化。 */ () => setShowApiKey(!showApiKey)}
                    className="absolute right-3 top-1/2 -translate-y-1/2 p-2 text-gray-400 hover:text-gray-600 transition-colors"
                  >
                    {showApiKey ? <EyeOff className="w-4 h-4" /> : <Eye className="w-4 h-4" />}
                  </button>
                </div>
              </div>

              <div className="space-y-3">
                <label className="block text-sm font-bold text-gray-800">模型</label>
                <div ref={modelPickerRef} className="relative flex flex-col sm:flex-row gap-2">
                  <div className="relative flex-1">
                    <input
                      value={currentModel}
                      onFocus={/* 当前回调处理用户交互或异步状态变化。 */ () => aiModels.length > 0 && setModelDropdownOpen(true)}
                      onChange={/* 当前回调处理用户交互或异步状态变化。 */ e => {
                        setSettings({...settings, ai_model: e.target.value});
                        if (aiModels.length > 0) setModelDropdownOpen(true);
                      }}
                      onKeyDown={/* 当前回调处理用户交互或异步状态变化。 */ e => {
                        if (e.key === 'Escape') setModelDropdownOpen(false);
                        if (e.key === 'ArrowDown' && aiModels.length > 0) setModelDropdownOpen(true);
                      }}
                      className="w-full ios-input px-4 py-3 pr-10 rounded-xl"
                      placeholder="从接口读取或手动输入模型名"
                    />
                    <button
                      type="button"
                      onClick={/* 当前回调处理用户交互或异步状态变化。 */ () => aiModels.length > 0 && setModelDropdownOpen(/* 当前回调处理用户交互或异步状态变化。 */ open => !open)}
                      disabled={aiModels.length === 0}
                      className="absolute right-2 top-1/2 -translate-y-1/2 p-2 text-gray-400 hover:text-gray-600 disabled:opacity-30"
                      aria-label="展开模型列表"
                    >
                      <ChevronDown className={`w-4 h-4 transition-transform ${modelDropdownOpen ? 'rotate-180' : ''}`} />
                    </button>
                    {modelDropdownOpen && (
                      <div className="absolute left-0 right-0 top-[calc(100%+6px)] z-40 max-h-64 overflow-y-auto rounded-xl border border-gray-200 bg-white shadow-xl shadow-gray-200/70 py-1">
                        {visibleAIModels.length > 0 ? (
                          visibleAIModels.map(/* 当前回调处理集合中的单个元素。 */ model => (
                            <button
                              key={model}
                              type="button"
                              onClick={/* 当前回调处理用户交互或异步状态变化。 */ () => {
                                setSettings({...settings, ai_model: model});
                                setModelDropdownOpen(false);
                              }}
                              className="w-full px-4 py-2.5 text-left text-sm text-gray-700 hover:bg-blue-50 hover:text-brand flex items-center justify-between gap-3"
                            >
                              <span className="truncate">{model}</span>
                              {model === currentModel && <Check className="w-4 h-4 shrink-0 text-brand" />}
                            </button>
                          ))
                        ) : (
                          <div className="px-4 py-3 text-sm text-gray-400">没有匹配的模型</div>
                        )}
                      </div>
                    )}
                  </div>
                  <button
                    type="button"
                    onClick={/* 当前回调处理用户交互或异步状态变化。 */ () => loadAIModels(undefined, true)}
                    disabled={modelsLoading}
                    className="px-4 py-3 rounded-xl bg-gray-100 text-gray-700 hover:bg-gray-200 disabled:opacity-60 font-bold flex items-center justify-center gap-2 whitespace-nowrap"
                  >
                    <RefreshCw className={`w-4 h-4 ${modelsLoading ? 'animate-spin' : ''}`} />
                    读取模型
                  </button>
                  <button
                    type="button"
                    onClick={testConnection}
                    disabled={connectionTestLoading}
                    className="px-4 py-3 rounded-xl bg-gray-100 text-gray-700 hover:bg-gray-200 disabled:opacity-60 font-bold flex items-center justify-center gap-2 whitespace-nowrap cursor-pointer"
                  >
                    <Zap className={`w-4 h-4 ${connectionTestLoading ? 'animate-spin' : ''}`} />
                    测试连接
                  </button>
                </div>
                {modelError ? (
                  <p className="text-xs text-red-500">{modelError}</p>
                ) : (
                  <p className="text-xs text-gray-500">
                    {aiModels.length > 0 ? `已从当前 API 地址读取到 ${aiModels.length} 个模型` : '模型列表从当前 API 地址读取，也可以手动输入模型名'}
                  </p>
                )}
                {connectionTestMessage && (
                  <div className={`rounded-lg px-3 py-2 text-xs font-medium ${connectionTestMessage.type === 'success' ? 'bg-green-50 text-green-700 border border-green-100' : 'bg-red-50 text-red-700 border border-red-100'}`}>
                    {connectionTestMessage.type === 'success' ? '✓ ' : '✗ '}{connectionTestMessage.text}
                  </div>
                )}
              </div>

              <div className="space-y-3">
                <label className="block text-sm font-bold text-gray-800">轻量任务模型（可选）</label>
                <input
                  type="text"
                  value={settings.ai_light_model || ''}
                  onChange={/* 当前回调更新轻量任务模型配置，不影响上方主模型与下方视觉模型。 */ event => setSettings({ ...settings, ai_light_model: event.target.value })}
                  className="w-full ios-input px-4 py-3 rounded-xl text-sm"
                  placeholder="例如 qwen-turbo；留空则回退上方模型"
                />
                <p className="text-xs text-gray-500">意图提取、选品解析、上架写稿与话术草拟改用此模型以降低开销；留空则回退上方模型。已填写但调用失败时直接报错，不静默改用上方模型。与上方模型共用 API 地址和密钥。</p>
              </div>

              <div className="space-y-3">
                <label className="block text-sm font-bold text-gray-800">买家图片理解模型（可选）</label>
                <input
                  type="text"
                  value={settings.ai_vision_model || ''}
                  onChange={/* 当前回调更新独立的视觉模型配置，不影响普通文本模型。 */ event => setSettings({ ...settings, ai_vision_model: event.target.value })}
                  className="w-full ios-input px-4 py-3 rounded-xl text-sm"
                  placeholder="例如 qwen3-vl-plus；留空则关闭图片理解"
                />
                <p className="text-xs text-gray-500">仅当买家发送图片且此处配置了视觉模型时，系统才会安全下载图片并调用该模型；普通文字仍使用上方模型。两者共用 API 地址和密钥。</p>
              </div>

              <div className="space-y-3">
                <label className="block text-sm font-bold text-gray-800">费用单价（可选）</label>
                <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
                  <div>
                    <label htmlFor="ai-prompt-price" className="block text-xs text-gray-600 mb-1">输入单价（元 / 百万 Token）</label>
                    <input
                      id="ai-prompt-price"
                      type="number"
                      inputMode="decimal"
                      min="0"
                      step="0.01"
                      value={promptPriceInput}
                      onChange={/* 当前回调把输入的元单价换算为微元后写入设置草稿。 */ event => handlePromptPriceChange(event.target.value)}
                      className="w-full ios-input px-4 py-3 rounded-xl text-sm"
                      placeholder="例如 2"
                    />
                  </div>
                  <div>
                    <label htmlFor="ai-completion-price" className="block text-xs text-gray-600 mb-1">输出单价（元 / 百万 Token）</label>
                    <input
                      id="ai-completion-price"
                      type="number"
                      inputMode="decimal"
                      min="0"
                      step="0.01"
                      value={completionPriceInput}
                      onChange={/* 当前回调把输入的元单价换算为微元后写入设置草稿。 */ event => handleCompletionPriceChange(event.target.value)}
                      className="w-full ios-input px-4 py-3 rounded-xl text-sm"
                      placeholder="例如 8"
                    />
                  </div>
                </div>
                <p className="text-xs text-gray-500">仅用于“AI 用量与费用”面板的估算，不影响模型调用；留空或 0 表示不估算费用。</p>
              </div>

              <div className="p-3 bg-blue-50 rounded-xl text-xs text-blue-700">
                <strong>常见 AI 服务:</strong>
                <ul className="list-disc list-inside mt-1 space-y-0.5">
                  <li>阿里云通义千问: https://dashscope.aliyuncs.com/compatible-mode/v1</li>
                  <li>OpenAI: https://api.openai.com/v1</li>
                </ul>
              </div>
            </div>
          </section>

          <AIUsagePanel />
        </div>

        {/* Right Column */}
        <div className="space-y-8">
          <section className="space-y-4">
            <h3 className="text-lg font-extrabold text-gray-800 flex items-center gap-2">
              <div className="p-1.5 rounded-lg bg-amber-500 text-white">
                <ShieldCheck className="w-4 h-4" />
              </div>
              远程过滑块配置
            </h3>

            <div className="ios-card rounded-xl p-6 bg-white space-y-5">
              <div className="space-y-2">
                <label className="block text-sm font-bold text-gray-800">服务地址</label>
                <input
                  type="url"
                  value={settings['captcha.remote_service_url'] || ''}
                  onChange={/* 当前回调处理用户交互或异步状态变化。 */ event => setSettings({...settings, 'captcha.remote_service_url': event.target.value})}
                  className="w-full ios-input px-4 py-3 rounded-xl text-sm"
                  placeholder="https://example.com/internal/captcha/solve"
                />
              </div>

              <div className="space-y-2">
                <label className="block text-sm font-bold text-gray-800">服务秘钥</label>
                <div className="relative">
                  <input
                    type={showCaptchaSecret ? 'text' : 'password'}
                    value={settings['captcha.remote_secret_key'] || ''}
                    onChange={/* 当前回调处理用户交互或异步状态变化。 */ event => setSettings({...settings, 'captcha.remote_secret_key': event.target.value})}
                    className="w-full ios-input px-4 py-3 pr-12 rounded-xl font-mono text-sm"
                    autoComplete="off"
                    placeholder={settings['captcha.remote_secret_key_configured'] ? '已配置，如需替换请输入新密钥' : '请输入服务秘钥'}
                  />
                  <button
                    type="button"
                    onClick={/* 当前回调处理用户交互或异步状态变化。 */ () => setShowCaptchaSecret(!showCaptchaSecret)}
                    className="absolute right-3 top-1/2 -translate-y-1/2 p-2 text-gray-400 hover:text-gray-600"
                    title={showCaptchaSecret ? '隐藏秘钥' : '显示秘钥'}
                  >
                    {showCaptchaSecret ? <EyeOff className="w-4 h-4" /> : <Eye className="w-4 h-4" />}
                  </button>
                </div>
              </div>

              <label className="flex items-start gap-3 rounded-xl bg-amber-50 p-4 cursor-pointer">
                <input
                  type="checkbox"
                  checked={String(settings['captcha.remote_pass_cookies'] || '').toLowerCase() === 'true'}
                  onChange={/* 当前回调处理用户交互或异步状态变化。 */ event => setSettings({...settings, 'captcha.remote_pass_cookies': event.target.checked})}
                  className="mt-0.5 w-4 h-4 rounded border-gray-300"
                />
                <span>
                  <span className="block text-sm font-bold text-amber-900">允许向远程服务传递账号 Cookie</span>
                  <span className="block mt-1 text-xs text-amber-700">默认关闭。仅在信任远程服务且需要由其自动重取过期验证链接时开启。</span>
                </span>
              </label>

              <p className="text-xs text-gray-500">
                配置地址和秘钥后优先调用远程服务；只有网络不可用或超时才回退本机引擎，远程明确返回失败时不会重复触发本机验证。
              </p>
            </div>
          </section>

          <Sourcing1688Panel />

          <section className="space-y-4">
            <h3 className="text-lg font-extrabold text-gray-800 flex items-center gap-2">
              <div className="p-1.5 rounded-lg bg-gray-900 text-white">
                <LockKeyhole className="w-4 h-4" />
              </div>
              登录凭据
            </h3>

            <form onSubmit={handleCredentialsSave} className="ios-card rounded-xl p-6 bg-white space-y-5">
              <div className="space-y-2">
                <label className="block text-sm font-bold text-gray-800">登录用户名</label>
                <div className="relative">
                  <UserRound className="absolute left-4 top-1/2 -translate-y-1/2 w-4 h-4 text-gray-400" />
                  <input
                    type="text"
                    value={credentials.new_username}
                    onChange={/* 当前回调处理用户交互或异步状态变化。 */ event => setCredentials({...credentials, new_username: event.target.value})}
                    className="w-full ios-input pl-11 pr-4 py-3 rounded-xl text-sm"
                    autoComplete="username"
                  />
                </div>
              </div>

              <div className="space-y-2">
                <label className="block text-sm font-bold text-gray-800">当前密码</label>
                <div className="relative">
                  <input
                    type={showCurrentPassword ? 'text' : 'password'}
                    value={credentials.current_password}
                    onChange={/* 当前回调处理用户交互或异步状态变化。 */ event => setCredentials({...credentials, current_password: event.target.value})}
                    className="w-full ios-input px-4 py-3 pr-12 rounded-xl text-sm"
                    placeholder="用于确认当前身份"
                    autoComplete="current-password"
                  />
                  <button type="button" onClick={/* 当前回调处理用户交互或异步状态变化。 */ () => setShowCurrentPassword(!showCurrentPassword)} className="absolute right-3 top-1/2 -translate-y-1/2 p-2 text-gray-400 hover:text-gray-600" title={showCurrentPassword ? '隐藏密码' : '显示密码'}>
                    {showCurrentPassword ? <EyeOff className="w-4 h-4" /> : <Eye className="w-4 h-4" />}
                  </button>
                </div>
              </div>

              <div className="grid grid-cols-1 sm:grid-cols-2 gap-4">
                <div className="space-y-2">
                  <label className="block text-sm font-bold text-gray-800">新密码</label>
                  <div className="relative">
                    <input
                      type={showNewPassword ? 'text' : 'password'}
                      value={credentials.new_password}
                      onChange={/* 当前回调处理用户交互或异步状态变化。 */ event => setCredentials({...credentials, new_password: event.target.value})}
                      className="w-full ios-input px-4 py-3 pr-11 rounded-xl text-sm"
                      placeholder="不修改则留空"
                      autoComplete="new-password"
                    />
                    <button type="button" onClick={/* 当前回调处理用户交互或异步状态变化。 */ () => setShowNewPassword(!showNewPassword)} className="absolute right-2 top-1/2 -translate-y-1/2 p-2 text-gray-400 hover:text-gray-600" title={showNewPassword ? '隐藏密码' : '显示密码'}>
                      {showNewPassword ? <EyeOff className="w-4 h-4" /> : <Eye className="w-4 h-4" />}
                    </button>
                  </div>
                </div>
                <div className="space-y-2">
                  <label className="block text-sm font-bold text-gray-800">确认新密码</label>
                  <input
                    type={showNewPassword ? 'text' : 'password'}
                    value={credentials.confirm_password}
                    onChange={/* 当前回调处理用户交互或异步状态变化。 */ event => setCredentials({...credentials, confirm_password: event.target.value})}
                    className="w-full ios-input px-4 py-3 rounded-xl text-sm"
                    placeholder="再次输入新密码"
                    autoComplete="new-password"
                  />
                </div>
              </div>

              {credentialsMessage && (
                <div className={`flex items-start gap-2 rounded-xl px-3 py-2.5 text-sm font-medium ${credentialsMessage.type === 'success' ? 'bg-green-50 text-green-700' : 'bg-red-50 text-red-700'}`}>
                  <ShieldCheck className="w-4 h-4 mt-0.5 flex-shrink-0" />
                  <span>{credentialsMessage.text}</span>
                </div>
              )}

              <button
                type="submit"
                disabled={credentialsSaving || !credentials.new_username || !credentials.current_password}
                className="w-full bg-gray-900 hover:bg-black text-white px-5 py-3 rounded-xl font-bold text-sm flex items-center justify-center gap-2 transition-colors disabled:opacity-40"
              >
                <LockKeyhole className="w-4 h-4" />
                {credentialsSaving ? '正在更新...' : '更新登录凭据'}
              </button>
            </form>
          </section>

          {/* SMTP 配置已移至「通知设置」页面 */}
        </div>
      </div>

      {/* Save Button */}
      <div className="fixed bottom-10 right-10 z-30">
        <button
            onClick={handleSave}
            disabled={saving}
            className="ios-btn-primary px-10 py-5 rounded-xl text-lg shadow-2xl shadow-blue-200 flex items-center gap-3 transform hover:scale-105 active:scale-95 transition-all disabled:opacity-70"
        >
            <Save className="w-6 h-6" />
            {saving ? '保存中...' : '保存所有配置'}
        </button>
      </div>
    </div>
  );
};

export default Settings;
