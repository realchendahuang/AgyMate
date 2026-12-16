package colab

import _ "embed"

// Embedded VM-side and proxy-guard Python assets adapted from scarletkc/colab-playground (MIT).
var (
	//go:embed assets/watchdog.py
	watchdogScript string

	//go:embed assets/proxy_guard.py
	proxyGuardScript string

	//go:embed assets/llama_worker.py
	llamaWorkerScript string

	//go:embed assets/notebook_worker.py
	notebookWorkerScript string
)
