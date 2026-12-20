package synthesis

import (
	"fmt"
	"slices"
	"strings"
)

// CheckSequence verifies an inspection proposal before a graph exists.
// A name must come from this offer. Every input needs a compatible value
// produced by an earlier step. Type matching is not authority to execute.
func (o Offer) CheckSequence(order []string, decision Primitive) error {
	if o.Context == nil {
		if len(order) > 0 {
			return fmt.Errorf("no sequence offered")
		}
		return nil
	}
	inputs, outputs := o.Wiring(decision)
	nodes := map[string]bool{"arg": true}
	want := len(o.Primitives) + 1
	if o.Selection.Repeats() {
		want++
	}
	if len(order) != want || want > 64 {
		return fmt.Errorf("include all %d nodes exactly once", want)
	}
	finished := false
	for _, name := range order {
		p, ok := o.Primitives[name]
		if nodes[name] || !ok && name != "invoke" && !(name == "again" && o.Selection.Repeats()) {
			return fmt.Errorf("unexpected or repeated node %q", name)
		}
		if (p.Release != "") != finished {
			return fmt.Errorf("release owned inputs only after the terminal")
		}
		for dest, t := range inputs {
			if !strings.HasPrefix(dest, name+".") {
				continue
			}
			ready := false
			for src, typ := range outputs {
				producer, _, _ := strings.Cut(src, ".")
				if nodes[producer] && typ == t {
					ready = true
					break
				}
			}
			if !ready {
				return fmt.Errorf("%s needs a prior %s", dest, t)
			}
		}
		nodes[name] = true
		finished = finished || p.Terminal
	}
	if !finished {
		return fmt.Errorf("missing terminal")
	}
	return nil
}

// CheckLifecycle applies the ownership contract to the actual ordered
// graph, independently of the proposed sequence. A borrowed handle cannot
// be closed by the consumer. Each owned output needs exactly one release
// of that very output after its last use, even when types coincide.
func (o Offer) CheckLifecycle(effects []string, bind map[string]string) error {
	if o.Context == nil {
		return nil
	}
	if len(o.Context.Resources) == 0 || len(o.Context.Resources) > 8 {
		return fmt.Errorf("a bounded resource contract is required")
	}
	position := map[string]int{}
	terminal := 0
	var invokes []int
	for i, effect := range effects {
		if effect == "ir.invoke" {
			if terminal != 0 {
				return fmt.Errorf("decision after terminal")
			}
			invokes = append(invokes, i+1)
			continue
		}
		matched := false
		for name, p := range o.Primitives {
			if p.Effect != effect {
				continue
			}
			if matched || position[name] != 0 {
				return fmt.Errorf("repeated lifecycle step %s", name)
			}
			matched = true
			if (p.Release != "") != (terminal != 0) {
				return fmt.Errorf("lifecycle step %s is on the wrong side of the terminal", name)
			}
			position[name] = i + 1
			if p.Terminal {
				terminal = i + 1
			}
		}
		if !matched {
			return fmt.Errorf("unknown lifecycle effect %s", effect)
		}
	}
	if len(position) != len(o.Primitives) || terminal == 0 {
		return fmt.Errorf("incomplete lifecycle")
	}
	expected := 1
	if o.Selection.Repeats() {
		expected++
	}
	if len(invokes) != expected {
		return fmt.Errorf("expected %d checked decision calls", expected)
	}
	position["invoke"] = invokes[0]
	if len(invokes) == 2 {
		position["again"] = invokes[1]
	}
	for dest, src := range bind {
		consumer, _, _ := strings.Cut(dest, ".")
		producer, _, _ := strings.Cut(src, ".")
		if position[consumer] == 0 || producer != "arg" && (position[producer] == 0 || position[producer] >= position[consumer]) {
			return fmt.Errorf("%s needs an earlier producer for %s", dest, src)
		}
	}
	releases, resources := map[string]bool{}, map[string]bool{}
	for _, r := range o.Context.Resources {
		node, field, ok := strings.Cut(r.Port, ".")
		typ := o.Primitives[node].Out[field]
		if node == "arg" {
			typ = o.Inputs[field]
		}
		deadline, valid := strings.CutPrefix(r.Deadline, "arg.")
		if !ok || typ == "" || resources[r.Port] || r.Limit != 1 || !valid || o.Inputs[deadline] != "duration" {
			return fmt.Errorf("invalid resource, limit or deadline on %s", r.Port)
		}
		resources[r.Port] = true
		if r.Ownership == "borrowed" {
			if r.Release != "" {
				return fmt.Errorf("borrowed resource %s must remain with its owner", r.Port)
			}
		} else if r.Ownership == "owned" {
			release, in, ok := strings.Cut(r.Release, ".")
			p := o.Primitives[release]
			if node == "arg" || !ok || in == "" || releases[release] || p.Release != in || p.In[in] != typ || bind[r.Release] != r.Port || position[release] <= terminal {
				return fmt.Errorf("resource %s requires one checked release after use", r.Port)
			}
			releases[release] = true
		} else {
			return fmt.Errorf("unknown ownership for %s", r.Port)
		}
		limit := len(effects) + 1
		if r.Release != "" {
			release, _, _ := strings.Cut(r.Release, ".")
			limit = position[release]
		}
		used, timed := false, false
		for dest, src := range bind {
			consumer, _, _ := strings.Cut(dest, ".")
			if src == r.Deadline && position[consumer] > 0 && position[consumer] <= terminal && (consumer == node || node == "arg" && consumesPort(bind, consumer, r.Port)) {
				timed = true
			}
			if src != r.Port || dest == r.Release {
				continue
			}
			if position[consumer] <= position[node] || position[consumer] >= limit || o.Primitives[consumer].Release != "" {
				return fmt.Errorf("use outside the lifetime of %s at %s", r.Port, dest)
			}
			used = true
		}
		if !used || !timed {
			return fmt.Errorf("resource %s needs a consumer and a bound deadline", r.Port)
		}
	}
	for name, p := range o.Primitives {
		if p.Release != "" && !releases[name] {
			return fmt.Errorf("unowned release at %s", name)
		}
	}
	return nil
}

func consumesPort(bind map[string]string, node, port string) bool {
	for dest, src := range bind {
		if strings.HasPrefix(dest, node+".") && src == port {
			return true
		}
	}
	return false
}

// Sequence is the actual implementation order, including separate
// invocations of a verified decision. Port names never become host calls.
func (o Offer) Sequence(effects []string) []string {
	var order []string
	for _, effect := range effects {
		if effect == "ir.invoke" {
			if slices.Contains(order, "invoke") {
				order = append(order, "again")
			} else {
				order = append(order, "invoke")
			}
			continue
		}
		for name, p := range o.Primitives {
			if p.Effect == effect {
				order = append(order, name)
				break
			}
		}
	}
	return order
}
