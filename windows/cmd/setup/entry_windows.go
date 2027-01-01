package main

import "os"

func main() {
	err := run()
	if err != nil {
		displayStage(failurePage(err))
		os.Exit(1)
	}
	progress.finish()
}

// A Windows error may contain a private path. Display only the specific
// failed step and the safe next action from the installer catalogue.
func failurePage(err error) setupPage {
	switch failed := err.(type) {
	case *setupFailure:
		return failed.page
	case launchFailure:
		switch failed.stage {
		case locateExecutable:
			return missingSetup.page
		case readParameters:
			return unreadableSetup.page
		case requestElevation:
			return accessDenied.page
		}
	}
	return unconfirmed.page
}
