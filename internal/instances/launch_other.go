//go:build !darwin

package instances

func collectProfileEnvOverrides(_ []string) []string {
	return nil
}

func launchAppPlatform(appBin string, _ bool, args []string, env []string, _ []string, logPath string, _ func() int) (int, error) {
	return launchDetachedExec(appBin, args, env, logPath)
}
