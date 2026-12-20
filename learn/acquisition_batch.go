package learn

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

func (x extensionCandidate) owns(id string) bool {
	if id == x.app.ID {
		return true
	}
	if x.plan.Proof != nil {
		for _, d := range x.plan.Proof.Decisions {
			if d.Symbol == id {
				return true
			}
		}
	}
	return false
}

func (x extensionCandidate) taskName() string {
	return "acquire/execute/" + synthesisHash(x.app.ID)[:24]
}

func (q *synthesisQueue) extensionGroup(lead extensionCandidate) []extensionCandidate {
	out := []extensionCandidate{lead}
	n := len(lead.plan.Proof.Decisions)
	for _, v := range q.extensions {
		if len(out) >= 4 || q.remaining > 0 && len(out) >= q.remaining {
			break
		}
		if lead.app.ID == v.app.ID || !slices.Equal(lead.plan.Observations, v.plan.Observations) {
			continue
		}
		t := q.st.Tasks["adapters/"+v.taskName()]
		if t == nil || t.Status != "ready" || t.Attempts != 0 || q.deferredOperation(v.app.ID) {
			continue
		}
		if n+len(v.plan.Proof.Decisions) > maxPathProbes {
			continue
		}
		n += len(v.plan.Proof.Decisions)
		out = append(out, v)
	}
	return out
}

type rejectedExtensions struct {
	reason   error
	byCaller map[string]error
}

func (r *rejectedExtensions) Error() string { return "private extension trial: " + r.reason.Error() }
func (r *rejectedExtensions) Unwrap() error { return r.reason }

// The ordinary scheduler can report more than one independent failure.
// Attribute only rejected jobs with an exact consumer or decision match.
// Never attribute the lead's failure to the entire group.
func trialRejection(st *SynthesisState, xs []extensionCandidate, err error) error {
	denied := errors.New("independent comparison rejected the candidate")
	if heldOutComparison(err) {
		return denied
	}
	r := &rejectedExtensions{reason: err, byCaller: map[string]error{}}
	for _, id := range st.Order {
		t := st.Tasks[id]
		if t == nil || t.Status != "rejected" {
			continue
		}
		if t.HeldOut || strings.Contains(strings.ToLower(t.Reason), "held-out") {
			return denied
		}
		for _, x := range xs {
			if x.owns(t.Name) && r.byCaller[x.app.ID] == nil {
				r.byCaller[x.app.ID] = fmt.Errorf("%s: %s", id, t.Reason)
			}
		}
	}
	return r
}

func (q *synthesisQueue) runExtensionGroup(ctx context.Context, lead extensionCandidate) error {
	group := q.extensionGroup(lead)
	for {
		if len(group) > 1 {
			q.opts.report("extension", "Checking %d independent bindings in one private build and probe replay", len(group))
		}
		err := q.installExtensions(ctx, group)
		if len(group) == 1 || ctx.Err() != nil {
			return err
		}
		var failures *rejectedExtensions
		if err != nil && !errors.As(err, &failures) {
			return err
		}
		keep := group[:1]
		for _, x := range group[1:] {
			t := q.st.Tasks["adapters/"+x.taskName()]
			if err == nil {
				q.chargePeer(t)
				t.Status, t.Artifact = "verified", q.published.SHA
			} else if failure := failures.byCaller[x.app.ID]; failure != nil {
				q.chargePeer(t)
				q.taskFailed(t, failure)
			} else {
				keep = append(keep, x)
			}
		}
		if err == nil {
			return nil
		}
		if failure := failures.byCaller[lead.app.ID]; failure != nil {
			return failure
		}
		// Inconclusive group failures spend no peer attempts. The lead gets
		// one smaller check and the queue will pick up uncharged peers.
		if len(keep) == len(group) {
			keep = keep[:1]
		}
		group = keep
		q.opts.report("extension", "Isolated failed participants. Rechecking %d binding(s) from the last verified installation", len(group))
	}
}

// The recognizer has already been induced. Finish checking compatible
// siblings before paying for a full private gate. This cannot queue a new
// investigation or provider call, and never delays explicitly selected work.
func (q *synthesisQueue) readyRecognizer(t *SynthesisTask, now time.Time) string {
	if q.catalog == nil || q.st.Focus != "" || !t.Acquisition || t.Stage != "adapters" || t.Attempts != 0 ||
		q.remaining > 0 || len(q.steer.Prefer) > 0 || len(t.Operations) != 1 {
		return ""
	}
	lead, ok := q.catalog.Assessments[t.Operations[0]]
	if !ok || lead.Proof == nil || len(lead.Observations) == 0 {
		return ""
	}
	available := 0
	for _, x := range q.extensions {
		if slices.Equal(x.plan.Observations, lead.Observations) && !q.deferredOperation(x.app.ID) {
			task := q.st.Tasks["adapters/"+x.taskName()]
			if task != nil && task.Attempts == 0 && task.eligible(now) {
				available++
			}
		}
	}
	if available >= 4 {
		return ""
	}
	for _, id := range q.st.Order {
		p := q.st.Tasks[id]
		if !p.Acquisition || p.Stage != "discovery" || !strings.HasPrefix(p.Name, "acquire/recognition/") || !p.eligible(now) {
			continue
		}
		for _, name := range p.Operations {
			a := q.catalog.Assessments[name]
			if a.Proof != nil && a.Needs == "" && !q.deferredOperation(name) && slices.Equal(lead.Observations, a.Observations) && len(a.Proof.Decisions)+len(lead.Proof.Decisions) <= maxPathProbes {
				return id
			}
		}
	}
	return ""
}
