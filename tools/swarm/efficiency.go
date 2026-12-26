package main

import "sort"

// Efficiency summarises where the project's work was decided: by an agent run (costs credits) or by the
// scheduler in code (gates, bounces, direct plans, which cost nothing). It is folded from the event log.
type Efficiency struct {
	Runs          int     `json:"runs"`
	FailedRuns    int     `json:"failedRuns"`
	ResumedRuns   int     `json:"resumedRuns"`
	Credits       float64 `json:"credits"`
	GatesPassed   int     `json:"gatesPassed"`
	GatesFailed   int     `json:"gatesFailed"`
	CodeDecisions int     `json:"codeDecisions"` // passed gates and scheduler handoffs (bounces)
	MedianTaskKB  float64 `json:"medianTaskKB"`  // size of the task text each run started with
}

func efficiency(evs []Event) Efficiency {
	var e Efficiency
	var sizes []int
	for _, ev := range evs {
		switch ev.Kind {
		case "run_start":
			sizes = append(sizes, len(ev.Detail))
			if ev.Status == "resumed" {
				e.ResumedRuns++
			}
		case "run_end":
			e.Runs++
			e.Credits += ev.Credits
			if ev.Status == "failed" {
				e.FailedRuns++
			}
		case "gate":
			if ev.Status == "passed" {
				e.GatesPassed++
				e.CodeDecisions++
			} else {
				e.GatesFailed++ // its decision is the scheduler handoff (or escalation) that follows
			}
		case "handoff":
			if ev.From == "swarm-scheduler" {
				e.CodeDecisions++
			}
		}
	}
	if len(sizes) > 0 {
		sort.Ints(sizes)
		e.MedianTaskKB = float64(sizes[len(sizes)/2]) / 1024
	}
	return e
}
