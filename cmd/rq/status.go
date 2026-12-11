package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
)

const msgStatusNotLoggedIn = "Not logged in. Run rq login."

var statusCommand = command{
	name:    "status",
	summary: "show your XP, streak and the Realms in play",
	run:     runStatus,
}

type progressDoc struct {
	XP struct {
		Total int `json:"total"`
	} `json:"xp"`
	Streak struct {
		Enabled   bool `json:"enabled"`
		Count     int  `json:"count"`
		Longest   int  `json:"longest"`
		RestWeeks int  `json:"rest_weeks"`
		Week      struct {
			ActiveDays int `json:"active_days"`
			Goal       int `json:"goal"`
		} `json:"week"`
	} `json:"streak"`
	Realms []struct {
		Title          string `json:"title"`
		State          string `json:"state"`
		QuestsCleared  int    `json:"quests_cleared"`
		QuestsRequired int    `json:"quests_required"`
		XPEarned       int    `json:"xp_earned"`
		XPAvailable    int    `json:"xp_available"`
		Quests         []struct {
			ID        string  `json:"id"`
			State     string  `json:"state"`
			NextStage *string `json:"next_stage"`
		} `json:"quests"`
	} `json:"realms"`
}

func runStatus(ctx context.Context, env Env, _ Args) (Report, error) {
	creds, err := readCredentials(env.ConfigDir)
	if err != nil {
		return Report{}, err
	}
	token := creds[originOf(env.Server)].Token
	if token == "" {
		return Report{}, playerError("%s", msgStatusNotLoggedIn)
	}
	reply, err := env.api().Progress(ctx, token)
	if err != nil {
		return Report{}, err
	}
	shown := displayServer(env.Server)
	switch {
	case reply.Code == http.StatusUnauthorized:
		return Report{}, playerError("%s", msgRevoked)
	case reply.Code == http.StatusTooManyRequests || reply.Code >= 500:
		return Report{}, serverErrorExit(shown, reply.Code)
	case reply.Code != http.StatusOK:
		return Report{}, fmt.Errorf("%s answered %d to the progress request", shown, reply.Code)
	}
	var doc progressDoc
	if err := json.Unmarshal(reply.Body, &doc); err != nil {
		return Report{}, fmt.Errorf("%s sent an answer rq cannot read: %w", shown, err)
	}
	return Report{Text: doc.text(), Fields: map[string]any{"progress": reply.Body}}, nil
}

func (d progressDoc) text() string {
	var b strings.Builder
	fmt.Fprintf(&b, "XP: %d\n", d.XP.Total)
	if s := d.Streak; s.Enabled {
		fmt.Fprintf(&b, "Streak: %d weeks (longest %d, rest weeks banked %d)\n", s.Count, s.Longest, s.RestWeeks)
		fmt.Fprintf(&b, "This week: %d of %d Active days\n", s.Week.ActiveDays, s.Week.Goal)
	}
	if len(d.Realms) == 0 {
		b.WriteString("No Realm in progress yet.\n")
		return b.String()
	}
	b.WriteString("Realms in play:\n")
	for _, r := range d.Realms {
		fmt.Fprintf(&b, "  %s: %s, %d of %d Quests cleared, %d / %d XP\n", r.Title, r.State, r.QuestsCleared, r.QuestsRequired, r.XPEarned, r.XPAvailable)
		for _, q := range r.Quests {
			fmt.Fprintf(&b, "    %s (%s)", q.ID, q.State)
			if q.NextStage != nil && *q.NextStage != "" {
				fmt.Fprintf(&b, ": next Stage %s", *q.NextStage)
			}
			b.WriteString("\n")
		}
	}
	return b.String()
}
