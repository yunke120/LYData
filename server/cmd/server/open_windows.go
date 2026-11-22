//go:build windows

package main

import (
	"fmt"
	"os/exec"
	"syscall"
)

// openBrowser 用系统默认浏览器打开 url。
func openBrowser(url string) {
	// rundll32 比 start 更可靠：不需要通过 cmd 解析 URL
	cmd := exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	if err := cmd.Start(); err != nil {
		fmt.Printf("无法自动打开浏览器，请手动访问: %s\n", url)
	}
}
