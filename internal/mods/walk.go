package mods

import "slices"

func (r *resolver) push(name string) { r.queue = append(r.queue, name) }

func (r *resolver) walk() error {
	names := make([]string, 0, len(r.targets))
	for n := range r.targets {
		names = append(names, n)
	}
	slices.Sort(names)
	for _, n := range names {
		r.push(n)
	}
	for steps := 0; len(r.queue) > 0; steps++ {
		if steps >= maxSteps {
			r.conflict(Conflict{Code: ConflictTooComplex})
			return nil
		}
		n := r.queue[0]
		r.queue = r.queue[1:]
		if err := r.settle(n); err != nil {
			return err
		}
	}
	return nil
}

// settle picks a version for one enabled mod and records its dependencies.
func (r *resolver) settle(name string) error {
	t := r.targets[name]
	if !t.enabled || t.builtin {
		return nil
	}
	if err := r.pick(name, t); err != nil {
		return err
	}
	if err := r.readDeps(name, t); err != nil {
		return err
	}
	for _, need := range r.needs {
		delete(need, name)
	}
	r.offers[name] = nil
	for _, d := range t.deps {
		if d.Kind == Incompatible {
			continue
		}
		// A ticked optional stays offered, so the page keeps its box; one
		// that was on already is not offered. A built-in mod follows the
		// Space Age flag, not a box (SPEC 9.7).
		builtin := r.targets[d.Name] != nil && r.targets[d.Name].builtin
		if d.optional() && !builtin && !r.wasOn(d.Name) && (r.wants(d, t) || !r.present(d.Name)) {
			r.offers[name] = append(r.offers[name], d)
		}
		if !d.required() && !r.wants(d, t) && !r.present(d.Name) {
			// The game holds an optional mod to this limit if anything turns
			// it on, later in this walk too.
			if d.Op != "" {
				r.need(d.Name, name, d)
			}
			continue
		}
		why := Reason{Code: WhyRequiredBy, Of: name}
		switch {
		case d.Kind == Recommended:
			why.Code = WhyRecommendedBy
		case !d.required():
			why.Code = WhyOptionalOf
		}
		r.need(d.Name, name, d)
		dt := r.targets[d.Name]
		switch {
		case dt == nil:
			r.targets[d.Name] = &target{enabled: true, why: why}
			r.push(d.Name)
		case dt.builtin || dt.off:
			// checked once the walk is done
		default:
			// Mods this change touches, or that it pulls in, are shown in
			// the plan; untouched chains of installed mods are not.
			again := !dt.enabled || (!dt.fixed && (dt.version == "" || !d.Allows(dt.version)))
			if dt.why == (Reason{}) && (again || t.why != (Reason{})) {
				dt.why = why
			}
			if again {
				dt.enabled = true
				r.push(d.Name)
			}
		}
	}
	return nil
}

// need records that requirer depends on mod as d says.
func (r *resolver) need(mod, requirer string, d Dep) {
	if r.needs[mod] == nil {
		r.needs[mod] = map[string]Dep{}
	}
	r.needs[mod][requirer] = d
}

// wasOn reports whether a mod was installed and on before this change.
func (r *resolver) wasOn(name string) bool {
	t := r.targets[name]
	return t != nil && t.installed && t.fromEnabled
}

func (r *resolver) present(name string) bool {
	t := r.targets[name]
	return t != nil && t.enabled
}

func (r *resolver) pick(name string, t *target) error {
	if t.fixed {
		return nil
	}
	ok := func(v string) bool {
		for _, d := range r.needs[name] {
			if !d.Allows(v) {
				return false
			}
		}
		return true
	}
	if t.installed && !t.newest && ok(t.from) {
		t.version, t.release = t.from, nil
		return nil
	}
	mod, err := r.mod(name)
	if err != nil {
		return err
	}
	t.notOnPortal = mod == nil
	t.version, t.release = "", nil
	if mod != nil {
		if rel := mod.Newest(r.line, ok); rel != nil {
			if !t.installed || rel.Version != t.from {
				t.release = rel
			}
			t.version = rel.Version
		}
	}
	if t.version == "" && t.installed && ok(t.from) {
		t.version = t.from
	}
	return nil
}

func (r *resolver) readDeps(name string, t *target) error {
	var raw []string
	switch {
	case t.upload != nil:
		raw = t.upload.Dependencies
	case t.release != nil:
		raw = t.release.Dependencies
	case t.installed && t.version == t.from && t.localDeps != nil:
		// The installed zip or folder says, so a change that keeps it needs
		// no portal (SPEC 9.2). Nil means its info.json could not be read.
		raw = t.localDeps
	case t.version != "":
		mod, err := r.mod(name)
		if err != nil {
			return err
		}
		if rel := findRelease(mod, t.version, ""); rel != nil {
			raw = rel.Dependencies
		}
	}
	t.deps = t.deps[:0]
	for _, s := range raw {
		d, err := ParseDep(s)
		if err != nil {
			r.conflict(Conflict{Code: ConflictBadDep, Mod: name, Text: s})
			continue
		}
		if d.Name != name {
			t.deps = append(t.deps, d)
		}
	}
	return nil
}
