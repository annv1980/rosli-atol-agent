package main

import "github.com/annv1980/rosli-atol-agent/windows/internal/agent"

func earlierSlotImage(buildIdentity) bool { return false }

func accessForSetup(_ installationPayload) func(agent.SetupTarget) (agent.Access, error) {
	return installedAccess
}
