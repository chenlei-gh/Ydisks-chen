import { afterEach, describe, expect, test } from 'vitest';
import { pathByRoute, routeByPath, routeFromLocation } from './routes';

describe('应用路由映射', /* 路由映射测试覆盖地址解析、反向映射与未知地址回退。 */ () => {
  afterEach(/* 当前回调还原被测试替换的全局 window。 */ () => {
    Reflect.deleteProperty(globalThis, 'window');
  });

  test('反向映射为每个页面返回规范地址', /* 当前回调验证 pathByRoute 与 routeByPath 互为逆映射。 */ () => {
    // path 是规范地址；route 是该地址对应的业务页面标识。
    for (const /* path 与 route 分别是规范地址及其业务页面标识。 */ [path, route] of Object.entries(routeByPath)) {
      expect(pathByRoute[route]).toBe(path);
    }
  });

  test('已知地址解析为对应业务页面', /* 当前回调验证 routeFromLocation 按 pathname 查表。 */ () => {
    Object.defineProperty(globalThis, 'window', { value: { location: { pathname: '/app/rules' } }, configurable: true });
    expect(routeFromLocation()).toBe('rules');
  });

  test('每日简报地址解析为独立路由标识', /* 当前回调验证第十五批新增地址不会落入未知地址回退。 */ () => {
    // 模拟浏览器地址栏直接访问每日简报规范路径。
    Object.defineProperty(globalThis, 'window', { value: { location: { pathname: '/app/resale-daily-brief' } }, configurable: true });
    expect(routeFromLocation()).toBe('resale-daily-brief');
    expect(pathByRoute['resale-daily-brief']).toBe('/app/resale-daily-brief');
  });

  test('货源导入与直发待采购地址解析为独立路由标识', /* 当前回调验证两个新货源入口地址均可双向解析。 */ () => {
    // caseItem 是待验证的新路由地址与路由标识组合。
    for (const caseItem /* caseItem 是单组路径与路由标识对。 */ of [
      { path: '/app/resale-sourcing', route: 'resale-sourcing' as const },
      { path: '/app/resale-dropship', route: 'resale-dropship' as const },
    ]) {
      Object.defineProperty(globalThis, 'window', { value: { location: { pathname: caseItem.path } }, configurable: true });
      expect(routeFromLocation()).toBe(caseItem.route);
      expect(pathByRoute[caseItem.route]).toBe(caseItem.path);
    }
  });

  test('未知地址安全回退到仪表盘', /* 当前回调验证非法地址不会产生未定义路由。 */ () => {
    Object.defineProperty(globalThis, 'window', { value: { location: { pathname: '/unknown' } }, configurable: true });
    expect(routeFromLocation()).toBe('dashboard');
  });
});
