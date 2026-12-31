package swarm

import (
	"math"
	"regexp"
	"sort"
)

var roleWorkerNameRe = regexp.MustCompile(`^(?:narrator|monitor)(?:-\d+)?$`)

// IsRoleWorker reports whether a member is a system role worker (monitor or narrator)
// excluded from primary workstream progress counts, matching AGY hive.js.
func IsRoleWorker(name string, m *MemberRecord) bool {
	if m != nil {
		if m.Role == RoleMonitor || m.Role == RoleNarrator {
			return true
		}
	}
	if (m == nil || m.Role == "" || m.Role == RoleWorker) && roleWorkerNameRe.MatchString(name) {
		return true
	}
	return false
}

// ComputeProgress computes swarm progress and workstream statuses aligned with AGY hive.js.
func ComputeProgress(members MembersFile, plan *PlanFile, msgs []BoardMessage) ProgressSummary {
	summary := ProgressSummary{
		Workstreams: []WorkstreamProgress{},
	}

	// Find coordinator name (default "coordinator").
	leadName := RoleCoordinator
	for name, rec := range members.Members {
		if rec != nil && rec.Role == RoleCoordinator {
			leadName = name
			break
		}
	}

	// Track last post and last [done] post per agent, plus the last non-role post overall.
	lastByAgent := make(map[string]BoardMessage)
	doneSeqByAgent := make(map[string]int)
	var lastRegular *BoardMessage
	for i := range msgs {
		m := msgs[i]
		if m.Control != nil {
			continue
		}
		rec := members.Members[m.Agent]
		if !IsRoleWorker(m.Agent, rec) {
			cp := m
			lastRegular = &cp
		}
		lastByAgent[m.Agent] = m
		if IsDoneMessage(m.Text) {
			doneSeqByAgent[m.Agent] = m.Seq
		}
	}

	// Check if any non-killed, non-role team member is still actively working.
	// A member whose latest post is [done] (without live active work/activity on a
	// subsequent turn) has finished its turn even if members.json still carries
	// wake_mode="working" (e.g. T3 delegated workers that post [done] and exit
	// without calling bswarm_wait).
	isActivelyWorking := func(name string, rec *MemberRecord) bool {
		if rec == nil || rec.Killed || rec.EffectiveStatus() != "working" {
			return false
		}
		if lp, hasPost := lastByAgent[name]; hasPost && IsDoneMessage(lp.Text) && rec.Activity == "" {
			return false
		}
		return true
	}

	anyWorking := false
	for name, rec := range members.Members {
		if rec == nil || rec.Killed || IsRoleWorker(name, rec) {
			continue
		}
		if isActivelyWorking(name, rec) {
			anyWorking = true
			break
		}
	}

	// Closed matches hive.js: no active working team member and coordinator's final post is [done].
	summary.Closed = !anyWorking && lastRegular != nil && lastRegular.Agent == leadName && IsDoneMessage(lastRegular.Text)

	var planTasks map[string]string
	if plan != nil {
		planTasks = plan.Tasks
	}

	// Collect worker names deterministically.
	workerNames := make([]string, 0, len(members.Members))
	for name, rec := range members.Members {
		if rec == nil || name == leadName || rec.Role == RoleCoordinator || IsRoleWorker(name, rec) {
			continue
		}
		workerNames = append(workerNames, name)
	}
	sort.Strings(workerNames)

	for _, name := range workerNames {
		rec := members.Members[name]
		lp, hasPost := lastByAgent[name]
		doneSeq := doneSeqByAgent[name]
		latestIsDone := hasPost && IsDoneMessage(lp.Text)

		ws := WorkstreamProgress{
			Name:    name,
			Task:    planTasks[name],
			Killed:  rec.Killed,
			DoneSeq: doneSeq,
		}
		if hasPost {
			ws.LastSeq = lp.Seq
		}

		switch {
		case rec.Killed:
			summary.Killed++
			if !hasPost || rec.Phase == "FAILED" {
				ws.Status = "stopped"
				summary.Stopped++
			} else {
				ws.Status = "done"
				summary.Done++
			}
		case isActivelyWorking(name, rec):
			ws.Status = "working"
			summary.Working++
		case latestIsDone || doneSeq > 0 || (hasPost && summary.Closed):
			ws.Status = "done"
			summary.Done++
		case hasPost:
			ws.Status = "waiting"
			summary.Waiting++
		default:
			ws.Status = "queued"
			summary.Queued++
		}

		summary.Total++
		summary.Workstreams = append(summary.Workstreams, ws)
	}

	if summary.Total > 0 {
		summary.Percent = int(math.Round(float64(summary.Done) * 100.0 / float64(summary.Total)))
	}
	return summary
}
