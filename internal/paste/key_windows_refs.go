//go:build !windows

package paste

// windowsKeyCombo / windowsVKForKey 只在 windows 构建（windows.go）与跨平台
// 单测（key_windows_test.go）里被引用；golangci-lint 的 unused 不把测试算作
// 使用方，因此这里保留一个非 windows 构建的引用点，避免 linux lint 误报。
var _ = windowsKeyCombo
