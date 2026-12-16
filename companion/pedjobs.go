package main

import (
	_ "embed"
	"strings"
	"sync"
)

// The job each ped model is made for (2.0.25). GTA VI's ped model names say what most service, police and gang
// peds are (s_f_y_aa_dancernine1ninecuban_00: a dancer at the Nine 1 Nine club; s_m_x_aa_constructionworker_00:
// a construction worker). pedjobs_data.txt maps every such model to its job (tests/gen_pedjobs.py builds it from
// pedmodels_data.txt). A model's job is fixed: it's the NPC's occupation from the first moment, it overrides
// whatever a bio, a quick bio or a random pick said, it can't be changed by the AI, and everything built on the
// occupation (schedule, workplace, prompts) follows it. Models with no fixed job (generic ambient people, story
// characters without one, mission extras) keep a guessed job that fits their look and wealth.

//go:embed pedjobs_data.txt
var pedJobsData string

var (
	pedJobsOnce sync.Once
	pedJobs     map[string]string
)

// modelJob: the fixed job of this ped model ("" = none).
func modelJob(model string) string {
	pedJobsOnce.Do(func() {
		pedJobs = map[string]string{}
		for _, l := range strings.Split(pedJobsData, "\n") {
			l = strings.TrimSpace(l)
			if l == "" || strings.HasPrefix(l, "#") {
				continue
			}
			if m, j, ok := strings.Cut(l, "|"); ok && j != "" {
				pedJobs[strings.ToLower(m)] = j
			}
		}
	})
	return pedJobs[strings.ToLower(strings.TrimSpace(model))]
}

// enforceModelJob: the model's job wins over every other occupation the NPC has (the record, its bio, its quick
// bio). Caller holds whatever lock protects n. True when something was corrected.
func enforceModelJob(n *NPC) bool {
	j := modelJob(n.ModelName)
	if j == "" {
		return false
	}
	changed := false
	if n.Occupation != j {
		n.Occupation, changed = j, true
	}
	if n.Bio != nil && n.Bio.Occupation != j {
		n.Bio.Occupation, changed = j, true
	}
	if n.Quick != nil && n.Quick.Occupation != j {
		n.Quick.Occupation, changed = j, true
	}
	n.OccFitted = true
	return changed
}

// (2.0.90) What people who work somewhere (or belong to something) know about it. Only what the game itself shows:
// its ped models, clothing, map places. Nothing made up: where the game says nothing, nothing is said.
var employerFacts = []struct{ key, facts string }{
	{"cellerica", "Cellerica, as you know it from the inside: it has its own Cellerica Center and a mansion, its own staff " +
		"(executives, security guards, bartenders, tour guides who show visitors round) and a following: recruits, " +
		"devoted members (outsiders call the most hooked ones addicts) and people who live at the mansion. It sells its own " +
		"branded athletic wear (crop tops, training shorts, caps). You know it well and have your own feelings about it; " +
		"don't invent official facts, figures or leaders' names beyond this - talk about it the way an insider talks about their own world."},
}

// workplaceNote: what someone knows about the place their model's job ties them to ("" when nothing is known).
func workplaceNote(n NPC) string {
	m := strings.ToLower(n.ModelName)
	job := strings.ToLower(n.Occupation)
	for _, e := range employerFacts {
		if strings.Contains(m, e.key) || strings.Contains(job, e.key) {
			return e.facts
		}
	}
	return ""
}
