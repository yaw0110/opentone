package api

import (
	"context"
	"errors"
	"fmt"
	"log"

	"github.com/yaw0110/opentone/sidecar/internal/plugin"
	"github.com/yaw0110/opentone/sidecar/internal/tools"
)

// pluginTools let the assistant and external agents manage 音源插件 (PLUGIN-SPEC §7.4: the
// assistant may install plugins). Installing or upgrading always asks the user in the window, whatever
// the approval mode; settings have no tool, so credentials never pass through a model.
func (s *Server) pluginTools() []tools.Tool {
	codeOrURL := map[string]any{
		"code": strProp("插件的完整 JS 源码（含 // ==OpenTonePlugin== 注释头）。与 url 二选一"),
		"url":  strProp("插件文件的 https 链接。与 code 二选一"),
	}
	id := strProp("插件 id，来自 list_plugins")
	return []tools.Tool{
		{Risk: tools.RiskRead, Name: "list_plugins",
			Description: "列出已安装的音源插件：id、名称、版本、它提供的音源（每个音源有自己的 id、名称、能力、会访问的网站、是否在运行、设置项是否已填），以及插件整体是否启用、加载错误。一个插件提供一个或多个音源；歌曲里的平台 id 是音源 id，不是插件 id。",
			Schema:      emptySchema(),
			Call:        s.toolListPlugins},
		{Risk: tools.RiskRead, Name: "inspect_plugin", OpenWorld: true,
			Description: "检查一个音源插件但不安装：解析注释头、在沙箱里逐个音源试加载，返回插件的 id、版本、它带的音源（各自的 id、能力、会访问的网站、设置项），以及与已装版本相比是安装 / 升级 / 重装 / 降级、升级会新增或移除哪些音源、会接管哪些已单独安装的音源；不合格时返回可读的原因。写插件时先用它自查。插件接口见 OpenTone 的 PLUGIN-API 文档。",
			Schema:      objSchema(nil, codeOrURL),
			Call:        s.toolInspectPlugin},
		{Risk: tools.RiskWrite, Idempotent: true, Name: "install_plugin", OpenWorld: true,
			Description: "安装或升级音源插件（一个插件可以带多个音源，安装、升级、卸载都按插件）。检查通过后，一定会在 OpenTone 窗口里弹出安装确认框（逐个列出音源与它们会访问的网站），用户点「安装」才会装，70 秒不操作视为拒绝；窗口没开时失败。装好后各音源默认启用。需要登录凭证的音源，请提醒用户自己在「设置 → 音源」里填写，不要索要或传递凭证。",
			Schema:      objSchema(nil, codeOrURL),
			Summary: func(a map[string]any) string {
				if u := argString(a, "url"); u != "" {
					return "从 " + u + " 安装音源插件（还会在窗口里确认）"
				}
				return "安装 AI 提交的音源插件代码（还会在窗口里确认）"
			},
			Call: s.toolInstallPlugin},
		{Risk: tools.RiskWrite, Idempotent: true, Name: "set_plugin_enabled",
			Description: "启用或停用一个已安装的音源插件。停用后它不再运行，搜索里不再出现，歌单里它的歌保留但暂时不能播。",
			Schema: objSchema([]string{"plugin_id", "enabled"}, map[string]any{
				"plugin_id": id,
				"enabled":   map[string]any{"type": "boolean", "description": "true 启用，false 停用"},
			}),
			Summary: func(a map[string]any) string {
				if v, _ := a["enabled"].(bool); v {
					return "启用音源插件 " + argString(a, "plugin_id")
				}
				return "停用音源插件 " + argString(a, "plugin_id")
			},
			Call: s.toolSetPluginEnabled},
		{Risk: tools.RiskDestructive, Idempotent: true, Name: "uninstall_plugin",
			Description: "卸载音源插件：删掉插件文件、它的 ot.store 存储与用户填的设置项。外部 agent 调用时会在 OpenTone 窗口里请用户确认，60 秒不操作视为拒绝。歌单里它的歌保留。",
			Schema:      objSchema([]string{"plugin_id"}, map[string]any{"plugin_id": id}),
			Summary:     func(a map[string]any) string { return "卸载音源插件 " + argString(a, "plugin_id") },
			Call:        s.toolUninstallPlugin},
	}
}

// pluginForModel is what tools return about one plugin (no sha256 noise, no setting values).
func pluginForModel(in plugin.Info) map[string]any {
	out := map[string]any{"id": in.ID, "name": in.Name, "version": in.Version, "enabled": in.Enabled,
		"running": in.Running, "hosts": in.Hosts, "settings": settingModels(in.Settings)}
	out["sources"] = sourceModels(in.Sources)
	if in.Caps != nil {
		out["caps"] = *in.Caps
	}
	if in.Error != "" {
		out["error"] = in.Error
	}
	if in.Description != "" {
		out["description"] = in.Description
	}
	return out
}

func previewForModel(pv *plugin.Preview) map[string]any {
	out := map[string]any{"id": pv.ID, "name": pv.Name, "version": pv.Version, "kind": pv.Kind, "caps": pv.Caps,
		"hosts": pv.Hosts, "new_hosts": pv.NewHosts, "settings": declModels(pv.Settings), "size": pv.Size}
	if pv.OldVersion != "" {
		out["old_version"] = pv.OldVersion
	}
	sources := make([]map[string]any, 0, len(pv.Sources))
	for _, s := range pv.Sources {
		sources = append(sources, map[string]any{"id": s.ID, "name": s.Name, "hosts": s.Hosts,
			"new_hosts": s.NewHosts, "caps": s.Caps, "settings": declModels(s.Settings)})
	}
	out["sources"] = sources
	out["added_sources"] = refModels(pv.AddedSources)
	out["removed_sources"] = refModels(pv.RemovedSources)
	out["takeover"] = refModels(pv.Takeover)
	return out
}

// declModels is declared settings as the model sees them (never a value).
func declModels(ds []plugin.SettingDecl) []map[string]any {
	out := make([]map[string]any, 0, len(ds))
	for _, d := range ds {
		out = append(out, map[string]any{"key": d.Key, "label": d.Label, "type": d.Type})
	}
	return out
}

// settingModels is the same for declared settings with their filled flag.
func settingModels(vs []plugin.SettingView) []map[string]any {
	out := make([]map[string]any, 0, len(vs))
	for _, v := range vs {
		out = append(out, map[string]any{"key": v.Key, "label": v.Label, "type": v.Type, "filled": v.Set})
	}
	return out
}

// sourceModels is what the model sees of each 音源 of an installed plugin.
func sourceModels(ss []plugin.SourceInfo) []map[string]any {
	out := make([]map[string]any, 0, len(ss))
	for _, s := range ss {
		m := map[string]any{"id": s.ID, "name": s.Name, "hosts": s.Hosts, "running": s.Running,
			"settings": settingModels(s.Settings)}
		if s.Caps != nil {
			m["caps"] = *s.Caps
		}
		if s.Description != "" {
			m["description"] = s.Description
		}
		if s.Error != "" {
			m["error"] = s.Error
		}
		if s.Stuck > 0 {
			m["stuck"] = s.Stuck
		}
		out = append(out, m)
	}
	return out
}

// refModels names sources or plugins in an install preview.
func refModels(rs []plugin.SourceRef) []map[string]any {
	out := make([]map[string]any, 0, len(rs))
	for _, r := range rs {
		out = append(out, map[string]any{"id": r.ID, "name": r.Name})
	}
	return out
}

func pluginToolErr(err error) error {
	var pe *plugin.ParseError
	if errors.As(err, &pe) {
		return tools.New(tools.CodeInvalidArgs, pe.Msg, "按提示改好后，可先用 inspect_plugin 检查")
	}
	if errors.Is(err, plugin.ErrNotInstalled) {
		return tools.New(tools.CodeNotFound, err.Error(), "先用 list_plugins 查看已安装的插件")
	}
	log.Printf("plugin tool: %v", err)
	return tools.New(tools.CodeInternal, "操作没有完成", "")
}

func (s *Server) toolListPlugins(context.Context, map[string]any) (any, error) {
	list := s.plugins.List()
	out := make([]map[string]any, 0, len(list))
	for _, in := range list {
		out = append(out, pluginForModel(in))
	}
	return map[string]any{"plugins": out}, nil
}

func pluginInput(args map[string]any) (plugin.InspectInput, error) {
	code, url := argString(args, "code"), argString(args, "url")
	if (code == "") == (url == "") {
		return plugin.InspectInput{}, tools.New(tools.CodeInvalidArgs, "code 与 url 必须给且只给一个", "")
	}
	return plugin.InspectInput{Text: code, URL: url, Origin: plugin.OriginText}, nil
}

func (s *Server) toolInspectPlugin(ctx context.Context, args map[string]any) (any, error) {
	in, err := pluginInput(args)
	if err != nil {
		return nil, err
	}
	pv, err := s.plugins.Inspect(ctx, in)
	if err != nil {
		return nil, pluginToolErr(err)
	}
	return previewForModel(pv), nil
}

func (s *Server) toolInstallPlugin(ctx context.Context, args map[string]any) (any, error) {
	in, err := pluginInput(args)
	if err != nil {
		return nil, err
	}
	pv, err := s.plugins.Inspect(ctx, in)
	if err != nil {
		return nil, pluginToolErr(err)
	}
	// Always the window, even when the call was approved in the conversation (ConfirmedInChat is
	// deliberately not read): installing runs third-party code that can reach the listed sites.
	if _, err := s.dispatchToUI(ctx, "plugin.install", map[string]any{"preview": pv}, agentOpTimeout("plugin.install")); err != nil {
		return nil, err
	}
	c, ok := tools.CallerFrom(ctx)
	// the install appends the platform to config.toml (enableNewPlatform): read-modify-write
	s.cfgMu.Lock()
	info, err := s.plugins.Install(pv.StageID, s.actorForCtx(c, ok))
	s.cfgMu.Unlock()
	if err != nil {
		return nil, pluginToolErr(err)
	}
	s.pluginsChanged(info.ID, "installed")
	out := pluginForModel(*info)
	out["kind"] = pv.Kind
	return map[string]any{"installed": out}, nil
}

func (s *Server) toolSetPluginEnabled(ctx context.Context, args map[string]any) (any, error) {
	id := argString(args, "plugin_id")
	enabled, ok := args["enabled"].(bool)
	if id == "" || !ok {
		return nil, tools.New(tools.CodeInvalidArgs, "需要 plugin_id 与 enabled", "")
	}
	c, cok := tools.CallerFrom(ctx)
	info, err := s.plugins.SetEnabled(id, enabled, s.actorForCtx(c, cok))
	if err != nil {
		return nil, pluginToolErr(err)
	}
	s.pluginsChanged(id, "updated")
	return map[string]any{"plugin": pluginForModel(*info)}, nil
}

func (s *Server) toolUninstallPlugin(ctx context.Context, args map[string]any) (any, error) {
	id := argString(args, "plugin_id")
	info, ok := s.plugins.Get(id)
	if id == "" || !ok {
		return nil, pluginToolErr(plugin.ErrNotInstalled)
	}
	c, cok := tools.CallerFrom(ctx)
	if !c.ConfirmedInChat() {
		payload := map[string]any{"plugin_id": id, "name": info.Name, "version": info.Version}
		if _, err := s.dispatchToUI(ctx, "plugin.uninstall", payload, agentOpTimeout("plugin.uninstall")); err != nil {
			return nil, err
		}
	}
	if err := s.plugins.Uninstall(id, s.actorForCtx(c, cok)); err != nil {
		return nil, pluginToolErr(err)
	}
	s.pluginsChanged(id, "uninstalled")
	return map[string]any{"uninstalled": id, "message": fmt.Sprintf("已卸载 %s", info.Name)}, nil
}
