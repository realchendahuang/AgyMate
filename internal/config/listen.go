package config

import (
	"fmt"
	"net"
	"strconv"
	"strings"
)

// ValidateListenAddr enforces a loopback-only Hub bind address. AgyMate is a
// local companion; binding 0.0.0.0/:port would expose the Hub before the
// runtime security guard can reject remote requests.
func ValidateListenAddr(addr string) error {
	addr = strings.TrimSpace(addr)
	if addr == "" {
		return fmt.Errorf("listenAddr 不能为空")
	}
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return fmt.Errorf("listenAddr 格式无效（需要 host:port）：%w", err)
	}
	host = strings.TrimSpace(host)
	if host == "" {
		return fmt.Errorf("listenAddr 不允许监听所有网卡，请使用 127.0.0.1:<port>")
	}
	if !strings.EqualFold(host, "localhost") {
		ip := net.ParseIP(host)
		if ip == nil || !ip.IsLoopback() {
			return fmt.Errorf("listenAddr 只允许 loopback（127.0.0.1 / localhost / ::1），收到 %q", host)
		}
	}
	p, err := strconv.Atoi(port)
	if err != nil || p < 1 || p > 65535 {
		return fmt.Errorf("listenAddr 端口无效：%q", port)
	}
	return nil
}
