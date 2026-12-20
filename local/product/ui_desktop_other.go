//go:build darwin || (linux && havenfixture)

package main

func uiPlatformDesktop() uiLaunchOutcome {
	return uiClassifyDesktopErr(platformDesktop())
}
