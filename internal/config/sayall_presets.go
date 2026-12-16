package config

// SayAllPreset is one built-in 10-key profile modeled on GetSayAll/sayall-market
// so users can apply Codex, Claude Code, Chrome, WeChat, media or full-keyboard
// layouts in one click without writing shortcuts by hand.
type SayAllPreset struct {
	ID          string            `json:"id"`
	Name        string            `json:"name"`
	AppHint     string            `json:"app_hint,omitempty"`
	Description string            `json:"description"`
	Mapping     map[string]string `json:"mapping"`
}

// SayAllBuiltinPresets returns ready-to-use 10-key profiles (Linux Ctrl defaults,
// with macOS Command variants where helpful).
func SayAllBuiltinPresets() []SayAllPreset {
	return []SayAllPreset{
		{
			ID:          "sayall-codex",
			Name:        "Codex（AI 编程）",
			AppHint:     "code|codex|cursor",
			Description: "左右切侧栏项目、下键查找、OK 提交、返回退格、音量上下翻页、电源 Esc",
			Mapping: map[string]string{
				"up":         "native",
				"down":       "macro(leftctrl+f)",
				"left":       "macro(leftshift+leftmeta+[)",
				"right":      "macro(leftshift+leftmeta+])",
				"enter":      "enter",
				"back":       "backspace",
				"home":       "phrase-picker",
				"volumeup":   "macro(pageup)",
				"volumedown": "macro(pagedown)",
				"power":      "esc",
				"f5":         "f24",
			},
		},
		{
			ID:          "sayall-claude-code",
			Name:        "Claude Code（AI 助手）",
			AppHint:     "claude",
			Description: "左右切会话、OK 提交、返回退格、音量上下翻页、电源停止回复",
			Mapping: map[string]string{
				"up":         "native",
				"down":       "native",
				"left":       "macro(leftshift+tab)",
				"right":      "macro(leftctrl+tab)",
				"enter":      "enter",
				"back":       "backspace",
				"home":       "phrase-picker",
				"volumeup":   "macro(pageup)",
				"volumedown": "macro(pagedown)",
				"power":      "esc",
				"f5":         "f24",
			},
		},
		{
			ID:          "sayall-chrome",
			Name:        "Chrome / 浏览器",
			AppHint:     "chrome|chromium|firefox",
			Description: "左右切标签、上/下翻页、OK 刷新、返回后退、电源关标签、主页新标签",
			Mapping: map[string]string{
				"up":         "macro(pageup)",
				"down":       "macro(pagedown)",
				"left":       "macro(leftctrl+leftshift+tab)",
				"right":      "macro(leftctrl+tab)",
				"enter":      "macro(leftctrl+r)",
				"back":       "macro(leftalt+left)",
				"home":       "macro(leftctrl+t)",
				"volumeup":   "macro(pageup)",
				"volumedown": "macro(pagedown)",
				"power":      "macro(leftctrl+w)",
				"f5":         "f24",
			},
		},
		{
			ID:          "sayall-wechat",
			Name:        "微信 / 聊天",
			AppHint:     "wechat|weixin|telegram",
			Description: "上下左右移光标、OK 发送、返回退格、音量上下翻页、电源隐藏窗口",
			Mapping: map[string]string{
				"up":         "native",
				"down":       "native",
				"left":       "native",
				"right":      "native",
				"enter":      "enter",
				"back":       "backspace",
				"home":       "macro(leftctrl+f)",
				"volumeup":   "macro(pageup)",
				"volumedown": "macro(pagedown)",
				"power":      "macro(leftctrl+h)",
				"f5":         "f24",
			},
		},
		{
			ID:          "sayall-jianying",
			Name:        "剪映 / 视频剪辑",
			AppHint:     "jianying|capcut|kdenlive",
			Description: "左右逐帧移动、OK 播放暂停、返回删除、主页撤销、电源 Esc",
			Mapping: map[string]string{
				"up":         "macro(up)",
				"down":       "macro(down)",
				"left":       "macro(left)",
				"right":      "macro(right)",
				"enter":      "space",
				"back":       "delete",
				"home":       "macro(leftctrl+z)",
				"volumeup":   "native",
				"volumedown": "native",
				"power":      "esc",
				"f5":         "f24",
			},
		},
		{
			ID:          "sayall-media",
			Name:        "影音（网易云 / 抖音）",
			AppHint:     "music|douyin|spotify",
			Description: "左右切歌、OK 播放暂停、上下音量、主页喜欢/收藏、电源隐藏",
			Mapping: map[string]string{
				"up":         "volumeup",
				"down":       "volumedown",
				"left":       "previoussong",
				"right":      "nextsong",
				"enter":      "playpause",
				"back":       "mute",
				"home":       "macro(leftctrl+l)",
				"volumeup":   "volumeup",
				"volumedown": "volumedown",
				"power":      "macro(leftctrl+m)",
				"f5":         "f24",
			},
		},
		{
			ID:          "sayall-presentation",
			Name:        "WPS / PPT 演示放映",
			AppHint:     "wps|wpp|libreoffice|impress",
			Description: "上下左右翻页与黑屏、OK 下一页、返回上一页、电源退出放映",
			Mapping: map[string]string{
				"up":         "macro(up)",
				"down":       "macro(down)",
				"left":       "macro(left)",
				"right":      "macro(right)",
				"enter":      "macro(right)",
				"back":       "macro(left)",
				"home":       "macro(leftshift+f5)",
				"volumeup":   "macro(up)",
				"volumedown": "macro(down)",
				"power":      "esc",
				"f5":         "f24",
			},
		},
		{
			ID:          "sayall-full-keyboard",
			Name:        "全键盘控制（Tab 焦点）",
			Description: "上下键按 Tab / Shift+Tab 切换控件焦点、左右移动、OK 确认、返回 Esc",
			Mapping: map[string]string{
				"up":         "macro(leftshift+tab)",
				"down":       "tab",
				"left":       "macro(left)",
				"right":      "macro(right)",
				"enter":      "enter",
				"back":       "esc",
				"home":       "macro(leftalt+tab)",
				"volumeup":   "macro(pageup)",
				"volumedown": "macro(pagedown)",
				"power":      "esc",
				"f5":         "f24",
			},
		},
	}
}
