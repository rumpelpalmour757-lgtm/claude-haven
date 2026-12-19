//go:build windows || darwin || (linux && havenfixture)

package main

import (
	"fmt"
	"havenlocal/internal/term"
	"os"
	"runtime"
)

func main() {
	platformInit()
	if !term.IsTerminal(int(os.Stdin.Fd())) || !term.IsTerminal(int(os.Stdout.Fd())) {
		fmt.Println("请在本机交互式终端运行。为保护口令和确认步骤，本版本不接受重定向。")
		return
	}
	stdoutFd := int(os.Stdout.Fd())
	app := newUIApp(os.Stdin, os.Stdout, uiHooks{
		goos:           runtime.GOOS,
		width:          func() int { return uiDetectTerminalWidth(stdoutFd) },
		getenv:         os.Getenv,
		account:        platformAccount,
		openUsers:      platformOpenUsers,
		openFolder:     platformOpenFolder,
		launchDesktop:  func() uiLaunchOutcome { return uiClassifyDesktopErr(platformDesktop()) },
		codePath:       platformCodePath,
		runVerifiedCLI: runVerifiedCLI,
		guardPanel:     guardPanel,
		guardLaunchOK:  guardLaunchOK,
		showEnrollment: showEnrollment,
		identifyProbe:  identifyProbe,
	})
	app.run()
}
