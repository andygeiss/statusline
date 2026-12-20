package codex

import (
	"path/filepath"

	"github.com/andygeiss/statusline/internal/git"
	"github.com/andygeiss/statusline/internal/render"
)

// snapshot mirrors the fields used from the Codex statusline state.
type snapshot struct {
	Thread struct {
		Model struct {
			DisplayName    string `json:"display_name"`
			ID             string `json:"id"`
			ReasoningLevel string `json:"reasoning_level"`
		} `json:"model"`
		Workspace struct {
			CWD string `json:"cwd"`
		} `json:"workspace"`
		Usage struct {
			Context struct {
				UsedPercentage *float64 `json:"used_percentage"`
			} `json:"context"`
		} `json:"usage"`
	} `json:"thread"`
	Account struct {
		RateLimits []struct {
			ID        string      `json:"limit_id"`
			Primary   *rateWindow `json:"primary_limit"`
			Secondary *rateWindow `json:"secondary_limit"`
		} `json:"rate_limits"`
	} `json:"account"`
}

type rateWindow struct {
	Minutes     int      `json:"window_minutes"`
	UsedPercent *float64 `json:"used_percent"`
}

func (s snapshot) render(home string) ([]byte, error) {
	var in render.Input
	in.Model.DisplayName = s.Thread.Model.DisplayName
	if in.Model.DisplayName == "" {
		in.Model.DisplayName = s.Thread.Model.ID
	}
	in.Effort.Level = s.Thread.Model.ReasoningLevel
	in.Workspace.CurrentDir = s.Thread.Workspace.CWD
	in.ContextWindow.UsedPercentage = s.Thread.Usage.Context.UsedPercentage
	for _, limit := range s.Account.RateLimits {
		if limit.ID != "codex" {
			continue
		}
		for _, window := range []*rateWindow{limit.Primary, limit.Secondary} {
			if window == nil || window.UsedPercent == nil {
				continue
			}
			switch window.Minutes {
			case 5 * 60:
				in.RateLimits.FiveHour = &render.RateWindow{UsedPercentage: *window.UsedPercent}
			case 7 * 24 * 60:
				in.RateLimits.SevenDay = &render.RateWindow{UsedPercentage: *window.UsedPercent}
			}
		}
	}
	opts := render.Options{Home: home}
	if filepath.IsAbs(in.Workspace.CurrentDir) {
		opts.Branch = git.Branch(in.Workspace.CurrentDir)
	}
	return render.CodexLine(in, opts)
}
