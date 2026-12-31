import React from 'react';
import { PageHeader } from '../../../../shared/ui/PageHeader';
import { DailyBriefPanel } from '../dailyBrief/components/DailyBriefPanel';
import { AdvancedModelsPanel } from '../dailyBrief/components/AdvancedModelsPanel';

/**
 * ResaleDailyBrief 组合每日经营简报设置/预览/发送面板与进阶只读模型观察面板。
 * 两个面板在页面内顶层静态引入，由 AuthenticatedShell 按路由懒加载本页面并经 manualChunks 隔离分片体积。
 */
const ResaleDailyBrief: React.FC = () => (
  <div className="space-y-6">
    <PageHeader
      title="每日简报"
      description="查看本地每日经营简报与进阶模型只读观察；全部指标来自本地数据库，不触发平台请求、不改价也不下架。"
    />
    <DailyBriefPanel />
    <AdvancedModelsPanel />
  </div>
);

export default ResaleDailyBrief;
