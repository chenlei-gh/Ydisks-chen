package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"path"
	"strconv"
	"strings"
)

// netdiskFileEntry 是从 file_list 或 file_keyword_search 响应中提取的最小文件标识信息。
type netdiskFileEntry struct {
	// FSID 是保留十进制文本形式的百度网盘文件标识，避免大整数精度损失。
	FSID string
	// Name 是 server_filename 等字段给出的文件名，用于父目录列表或搜索结果的名称匹配。
	Name string
	// Path 是响应明确提供的完整网盘路径，存在时优先于单纯文件名匹配。
	Path string
}

// buildShareArguments 组装路径或 fsid 分享参数，并返回本次有效提取码；override 优先于全局默认值。
func (c *mcpClient) buildShareArguments(ctx context.Context, remotePath string, override ItemShareOverride) (map[string]any, string, error) {
	// targetPath 是去除配置首尾空白后的白名单网盘路径。
	targetPath := strings.TrimSpace(remotePath)
	if targetPath == "" {
		return nil, "", errors.New("网盘路径不能为空")
	}
	// args 保存本次 tools/call 传入的参数字典，先拷贝固定参数再覆写计算字段。
	args := make(map[string]any, len(c.cfg.MCPExtraArgs)+3)
	// key、value 分别代表配置中固定补充参数的键和值。
	for key, value := range c.cfg.MCPExtraArgs {
		args[key] = value
	}
	// effectivePWD 保存条目覆盖后的提取码，响应未返回 pwd 时也用它补全买家文本。
	effectivePWD := override.PWD
	if effectivePWD == "" {
		effectivePWD = c.cfg.SharePWD
	}
	if effectivePWD != "" && !validSharePWD(effectivePWD) {
		return nil, "", errors.New("分享提取码必须是严格的 4 位字母或数字")
	}
	if c.cfg.MCPPwdArg != "" && effectivePWD == "" {
		return nil, "", errors.New("分享工具要求 pwd，请配置 share_pwd 或对应条目的 pwd")
	}
	if c.cfg.MCPFSIDArg == "" {
		if c.cfg.MCPPathArg == "" {
			return nil, "", errors.New("旧路径分享模式缺少 mcp_path_arg")
		}
		args[c.cfg.MCPPathArg] = targetPath
	} else {
		// fsidList 优先保存条目或固定参数中显式给出的 fsid_list，避免直接配置被路径查询覆盖。
		fsidList := ""
		if override.FSID == "" {
			// configuredList、hasConfiguredList、configErr 保存 mcp_extra_args 中显式 fsid_list 的规范化结果、存在标记与格式错误。
			configuredList, hasConfiguredList, configErr := configuredFSIDList(c.cfg.MCPExtraArgs, c.cfg.MCPFSIDArg)
			if configErr != nil {
				return nil, "", configErr
			}
			if hasConfiguredList {
				fsidList = configuredList
			}
		}
		if fsidList == "" {
			// fsid、resolveErr 保存显式条目或经列表/搜索解析出的数字文件标识。
			fsid, resolveErr := c.resolveShareFSID(ctx, targetPath, override.FSID)
			if resolveErr != nil {
				return nil, "", resolveErr
			}
			// encodedFSIDList 按百度实际参数协议编码为 JSON 数组字符串，例如 ["111"]，而不是数字数组或裸 id。
			encodedFSIDList, marshalErr := json.Marshal([]string{fsid})
			if marshalErr != nil {
				return nil, "", fmt.Errorf("编码 fsid_list 失败: %w", marshalErr)
			}
			fsidList = string(encodedFSIDList)
		}
		args[c.cfg.MCPFSIDArg] = fsidList
	}
	if c.cfg.MCPPwdArg != "" {
		args[c.cfg.MCPPwdArg] = effectivePWD
	}
	c.applySharePeriod(args, override)
	return args, effectivePWD, nil
}

// applySharePeriod 将条目显式 period 或全局默认有效天数写入 args；0 与全局关闭开关均表示省略该字段。
func (c *mcpClient) applySharePeriod(args map[string]any, override ItemShareOverride) {
	if c.cfg.MCPPeriodArg == "" {
		return
	}
	if override.Period != nil {
		if *override.Period > 0 {
			args[c.cfg.MCPPeriodArg] = *override.Period
		}
		return
	}
	if !c.cfg.DisableSharePeriod && c.cfg.SharePeriodDays > 0 {
		args[c.cfg.MCPPeriodArg] = c.cfg.SharePeriodDays
	}
}

// configuredFSIDList 从 extraArgs 读取 fsidArg 对应的显式文件标识，返回规范化 JSON 数组字符串、存在标记或格式错误。
func configuredFSIDList(extraArgs map[string]any, fsidArg string) (string, bool, error) {
	// raw、exists 保存固定参数中的原始 fsid_list 配置与存在标记，未配置时继续走路径解析。
	raw, exists := extraArgs[fsidArg]
	if !exists {
		return "", false, nil
	}
	// entries 保存待统一校验的数组项，字符串配置既接受裸数字，也接受 JSON 数组文本。
	var entries []any
	// typed 保存外部配置的实际类型，避免把对象或布尔值误当作文件标识。
	switch typed := raw.(type) {
	case string:
		// trimmed 是去除配置首尾空白后的裸 fsid 或 JSON 数组文本。
		trimmed := strings.TrimSpace(typed)
		if validFSID(trimmed) {
			entries = []any{trimmed}
			break
		}
		// decoded 保存 JSON 数组文本的精确数字解码结果。
		var decoded any
		// decodeErr 表示固定 fsid_list 既不是裸数字也不是合法 JSON 的格式错误。
		if decodeErr := decodeJSONWithNumbers([]byte(trimmed), &decoded); decodeErr != nil {
			return "", true, fmt.Errorf("解析固定的 %s 失败: %w", fsidArg, decodeErr)
		}
		// array、ok 保存 JSON 数组断言结果，对象、标量和 null 均不允许进入分享参数。
		array, ok := decoded.([]any)
		if !ok {
			return "", true, fmt.Errorf("固定的 %s 必须是数字字符串或 JSON 数组字符串", fsidArg)
		}
		entries = array
	case []any:
		entries = typed
	default:
		return "", true, fmt.Errorf("固定的 %s 必须是数字字符串、JSON 数组字符串或字符串数组", fsidArg)
	}
	if len(entries) == 0 {
		return "", true, fmt.Errorf("固定的 %s 不允许为空数组", fsidArg)
	}
	// fsids 保存校验后的十进制字符串，最终始终编码为百度要求的字符串数组而非数字数组。
	fsids := make([]string, 0, len(entries))
	// index、entry 分别表示当前数组位置与待校验的字符串或精确 JSON 数字。
	for index, entry := range entries {
		// fsid 是未经过浮点有损转换的候选文件标识。
		fsid := numericFSID(entry)
		if !validFSID(fsid) {
			return "", true, fmt.Errorf("固定的 %s 第 %d 项必须是非空十进制 fsid", fsidArg, index+1)
		}
		fsids = append(fsids, fsid)
	}
	// encoded、marshalErr 保存规范化数组字符串及序列化错误。
	encoded, marshalErr := json.Marshal(fsids)
	if marshalErr != nil {
		return "", true, fmt.Errorf("编码固定的 %s 失败: %w", fsidArg, marshalErr)
	}
	return string(encoded), true, nil
}

// resolveShareFSID 优先使用显式 fsid，否则按 path 查缓存并依次调用父目录列表和关键词搜索。
func (c *mcpClient) resolveShareFSID(ctx context.Context, remotePath string, explicitFSID string) (string, error) {
	if explicitFSID != "" {
		if !validFSID(explicitFSID) {
			return "", errors.New("显式 fsid 必须是数字字符串")
		}
		return explicitFSID, nil
	}
	if !strings.HasPrefix(remotePath, "/") {
		return "", errors.New("需要解析 fsid 的网盘路径必须以 / 开头")
	}
	// cleanPath 是用于路径匹配与缓存键的 POSIX 规范化网盘路径。
	cleanPath := path.Clean(remotePath)
	// cached、hit 保存路径缓存中的 fsid 与命中标记，命中时直接返回而不调用上游。
	if cached, hit := c.cachedFSID(cleanPath); hit {
		return cached, nil
	}
	// listResp、listErr 保存父目录 file_list 的工具响应与调用错误。
	listResp, listErr := c.callTool(ctx, c.cfg.MCPFileListTool, map[string]any{
		c.cfg.MCPDirectoryArg: path.Dir(cleanPath),
	})
	if listErr != nil {
		return "", fmt.Errorf("调用 file_list 解析 fsid 失败: %w", listErr)
	}
	// listData、dataErr 保存列表工具的结构化数据与 JSON 提取错误。
	listData, dataErr := toolResultData(listResp)
	if dataErr != nil {
		return "", fmt.Errorf("解析 file_list 数据失败: %w", dataErr)
	}
	// fsid、matched、matchErr 保存列表内按完整路径或唯一文件名匹配的结果。
	fsid, matched, matchErr := matchNetdiskFSID(extractNetdiskFiles(listData), cleanPath)
	if matchErr != nil {
		return "", matchErr
	}
	if !matched {
		// searchResp、searchErr 保存 file_keyword_search 的兜底响应与调用错误。
		searchResp, searchErr := c.callTool(ctx, c.cfg.MCPFileSearchTool, map[string]any{
			c.cfg.MCPKeywordArg: path.Base(cleanPath),
		})
		if searchErr != nil {
			return "", fmt.Errorf("调用 file_keyword_search 解析 fsid 失败: %w", searchErr)
		}
		// searchData、searchDataErr 保存搜索工具结构化数据与 JSON 提取错误。
		searchData, searchDataErr := toolResultData(searchResp)
		if searchDataErr != nil {
			return "", fmt.Errorf("解析 file_keyword_search 数据失败: %w", searchDataErr)
		}
		// fsid、matched、matchErr 改存搜索结果中的唯一匹配，禁止在多个不同 fsid 间猜测。
		fsid, matched, matchErr = matchNetdiskFSID(extractNetdiskFiles(searchData), cleanPath)
		if matchErr != nil {
			return "", matchErr
		}
	}
	if !matched {
		return "", fmt.Errorf("file_list 与 file_keyword_search 均未找到路径 %s 对应的唯一 fsid", cleanPath)
	}
	c.storeFSID(cleanPath, fsid)
	return fsid, nil
}

// cachedFSID 查询 cleanPath 对应的内存 fsid，命中时不发起任何上游请求。
func (c *mcpClient) cachedFSID(cleanPath string) (string, bool) {
	c.fsidMu.Lock()
	defer c.fsidMu.Unlock()
	// fsid、hit 保存缓存中的数字文件标识与命中标记。
	fsid, hit := c.fsidCache[cleanPath]
	return fsid, hit
}

// storeFSID 以 FIFO 顺序写入有界缓存，达到上限时淘汰最旧路径，避免长期运行无限增长。
func (c *mcpClient) storeFSID(cleanPath string, fsid string) {
	c.fsidMu.Lock()
	defer c.fsidMu.Unlock()
	// exists 表示该路径已在缓存中，重复写入只更新值而不新增 FIFO 顺序项。
	if _, exists := c.fsidCache[cleanPath]; exists {
		c.fsidCache[cleanPath] = fsid
		return
	}
	// limit 是当前实例的缓存容量，未经 normalize 的测试构造也使用安全默认值。
	limit := c.cfg.FSIDCacheSize
	if limit <= 0 {
		limit = defaultFSIDCacheSize
	}
	if len(c.fsidCache) >= limit && len(c.fsidOrder) > 0 {
		// oldestPath 是最早写入且尚未被淘汰的缓存键。
		oldestPath := c.fsidOrder[0]
		c.fsidOrder = c.fsidOrder[1:]
		delete(c.fsidCache, oldestPath)
	}
	c.fsidCache[cleanPath] = fsid
	c.fsidOrder = append(c.fsidOrder, cleanPath)
}

// toolResultData 优先返回 structuredContent，否则把文本 content 按带精确数字的 JSON 解码为任意对象或数组。
func toolResultData(result mcpToolResult) (any, error) {
	if result.StructuredContent != nil {
		return result.StructuredContent, nil
	}
	// textBody 是工具返回的完整 JSON 文本，不接受非 JSON 的说明文字作为文件数据。
	textBody := collectMCPText(result.Content)
	if textBody == "" {
		return nil, errors.New("工具响应没有 structuredContent 或 JSON 文本")
	}
	// data 保存 object、array 或其他合法 JSON 值，数字保留为 json.Number。
	var data any
	// decodeErr 保存工具文本不是合法 JSON 时的解析错误。
	if decodeErr := decodeJSONWithNumbers([]byte(textBody), &data); decodeErr != nil {
		return nil, decodeErr
	}
	return data, nil
}

// extractNetdiskFiles 递归遍历列表/搜索响应的 data、list 等包裹层，提取每个含 fsid 的文件对象。
func extractNetdiskFiles(data any) []netdiskFileEntry {
	// entries 按响应遍历顺序收集文件标识，重复包裹产生的同一 fsid 会在匹配阶段去重。
	entries := make([]netdiskFileEntry, 0)
	// walk 递归访问当前 JSON 值，value 可能是对象、数组或不再展开的标量。
	var walk func(value any)
	walk = func(value any) {
		// typed 保存当前 JSON 值的实际对象或数组类型，标量不进入任何 case。
		switch typed := value.(type) {
		case map[string]any:
			// fsid、hasFSID 保存当前对象直接声明的数字文件标识与存在标记。
			fsid, hasFSID := directEntryFSID(typed)
			if hasFSID {
				// entryPath 是对象明确返回的完整网盘路径，可能为空。
				entryPath := directEntryText(typed, []string{"path", "server_path", "serverPath", "file_path"})
				// entryName 是对象明确返回的文件名，缺失时可从完整路径末段补全。
				entryName := directEntryText(typed, []string{"server_filename", "filename", "file_name", "name"})
				if entryName == "" && entryPath != "" {
					entryName = path.Base(entryPath)
				}
				entries = append(entries, netdiskFileEntry{FSID: fsid, Name: entryName, Path: entryPath})
			}
			// nested 是当前对象中仍可能包含文件条目的子字段值。
			for _, nested := range typed {
				walk(nested)
			}
		case []any:
			// nested 是当前数组中的单个文件对象或包裹数组。
			for _, nested := range typed {
				walk(nested)
			}
		}
	}
	walk(data)
	return entries
}

// directEntryFSID 在当前对象直接字段中查找 fsid、fs_id 或 fsId，并校验其十进制表示。
func directEntryFSID(entry map[string]any) (string, bool) {
	// key 是当前尝试的 fsid 字段名，不读取泛化 id 以免误用目录或分享记录标识。
	for _, key := range []string{"fsid", "fs_id", "fsId"} {
		// raw、exists 保存候选字段原始值与存在标记。
		if raw, exists := entry[key]; exists {
			// fsid 是把字符串或 JSON 数字规范化后的十进制文件标识。
			fsid := numericFSID(raw)
			if validFSID(fsid) {
				return fsid, true
			}
		}
	}
	return "", false
}

// numericFSID 将字符串、json.Number 或有限整数 float64 转为十进制文本，其他类型返回空串。
func numericFSID(value any) string {
	// typed 保存候选 fsid 的实际 JSON 值类型，以选择不损失精度的转换方式。
	switch typed := value.(type) {
	case string:
		return strings.TrimSpace(typed)
	case json.Number:
		return typed.String()
	case float64:
		if math.IsNaN(typed) || math.IsInf(typed, 0) || math.Trunc(typed) != typed {
			return ""
		}
		return strconv.FormatFloat(typed, 'f', 0, 64)
	default:
		return ""
	}
}

// directEntryText 在当前对象直接字段中按 keys 顺序读取首个非空字符串，不跨层级猜测名称。
func directEntryText(entry map[string]any, keys []string) string {
	// key 是当前尝试的文件名或路径字段名。
	for _, key := range keys {
		// raw、exists 保存候选字段原始值与存在标记。
		if raw, exists := entry[key]; exists {
			// text、ok 保存字符串断言结果与类型匹配标记。
			if text, ok := raw.(string); ok {
				// trimmed 是去除空白后的文件名或路径。
				if trimmed := strings.TrimSpace(text); trimmed != "" {
					return trimmed
				}
			}
		}
	}
	return ""
}

// matchNetdiskFSID 优先匹配完整路径，再接受唯一文件名候选；多个不同 fsid 命中时返回歧义错误。
func matchNetdiskFSID(entries []netdiskFileEntry, targetPath string) (string, bool, error) {
	// exactMatches 保存完整路径与目标一致的唯一 fsid 集合。
	exactMatches := make(map[string]struct{})
	// nameMatches 保存文件名与目标末段一致的唯一 fsid 集合，供列表或搜索兜底。
	nameMatches := make(map[string]struct{})
	// targetName 是用于 file_list 与 file_keyword_search 匹配的目标文件名。
	targetName := path.Base(targetPath)
	// entry 是当前待匹配的响应文件条目。
	for _, entry := range entries {
		if !validFSID(entry.FSID) {
			continue
		}
		if entry.Path != "" && path.Clean(entry.Path) == targetPath {
			exactMatches[entry.FSID] = struct{}{}
		}
		if entry.Name == targetName || (entry.Path != "" && path.Base(entry.Path) == targetName) {
			nameMatches[entry.FSID] = struct{}{}
		}
	}
	if len(exactMatches) > 0 {
		return uniqueMatchedFSID(exactMatches, targetPath)
	}
	return uniqueMatchedFSID(nameMatches, targetPath)
}

// uniqueMatchedFSID 返回集合中唯一 fsid；空集合表示未命中，多个不同值表示无法安全确定目标文件。
func uniqueMatchedFSID(candidates map[string]struct{}, targetPath string) (string, bool, error) {
	if len(candidates) == 0 {
		return "", false, nil
	}
	if len(candidates) > 1 {
		return "", false, fmt.Errorf("路径 %s 匹配到多个不同 fsid，拒绝自动选择", targetPath)
	}
	// fsid 是集合中唯一经过校验的数字文件标识。
	for fsid := range candidates {
		return fsid, true, nil
	}
	return "", false, nil
}
