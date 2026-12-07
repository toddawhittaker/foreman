package mods

// inPlan reports whether a mod is in the plan for a reason other than
// being offered: on before this change, asked for, or required by a mod
// that is itself in the plan. Such a mod is never offered (SPEC 9.2). A mod
// only a ticked or recommended offer needs does not count, so ticking one
// box never hides another (SPEC 9.2).
func (r *resolver) inPlan(name string) bool {
	return r.fixed(name, map[string]bool{})
}

// fixed is inPlan; seen cuts dependency cycles. It follows every requirer,
// not only t.why, which names just the first.
func (r *resolver) fixed(name string, seen map[string]bool) bool {
	seen[name] = true
	if r.wasOn(name) {
		return true
	}
	t := r.targets[name]
	if t == nil || !t.enabled {
		return false
	}
	switch t.why.Code {
	case WhyOptionalOf, WhyRecommendedBy, WhyRequiredBy:
	default:
		return true
	}
	return r.requiredBy(name, func(n string) bool { return !seen[n] && r.fixed(n, seen) })
}

// misfits names the offered mods the plan leaves off that do not fit the
// world (SPEC 9.2). Fit is judged against the fixed part of the plan
// alone, so it is the same whichever parent offers the mod, and the same
// whatever is ticked. Offers the plan turns on are checked by the walk
// itself.
func (r *resolver) misfits() (map[string]bool, error) {
	out := map[string]bool{}
	judged := map[string]bool{}
	for n, offers := range r.offers {
		t := r.targets[n]
		if !t.enabled || t.remove || !t.changes() {
			continue // the plan shows no offers for it
		}
		for _, d := range offers {
			if judged[d.Name] || r.wants(d, t) || r.present(d.Name) || r.inPlan(d.Name) {
				continue
			}
			judged[d.Name] = true
			ok, err := r.fits(d.Name)
			if err != nil {
				return nil, err
			}
			if !ok {
				out[d.Name] = true
			}
		}
	}
	return out, nil
}

// fits reports whether the mod could be turned on without a conflict: it
// has a release on the world's line that meets the limit of every mod in
// the fixed part of the plan (inPlan) that names it, as a required,
// optional or recommended dependency, since SPEC 9.2 holds an optional
// limit even while its mod is off; and that release's own dependencies
// clash with nothing fixed. Mods that are only offers, ticked or not, do
// not count, so the offer rows stay the same whatever is ticked.
func (r *resolver) fits(name string) (bool, error) {
	var limits []Dep
	for n, t := range r.targets {
		if n == name || !t.enabled || !r.inPlan(n) {
			continue
		}
		for _, td := range t.deps {
			switch {
			case td.Name != name:
			case td.Kind == Incompatible:
				return false, nil
			default:
				limits = append(limits, td)
			}
		}
	}
	mod, err := r.mod(name)
	if err != nil || mod == nil {
		return false, err
	}
	rel := mod.Newest(r.line, func(v string) bool { return allows(limits, v) })
	if rel == nil {
		return false, nil
	}
	for _, s := range rel.Dependencies {
		dd, err := ParseDep(s)
		if err != nil || dd.Name == name {
			continue
		}
		dt := r.targets[dd.Name]
		switch {
		case dd.Kind == Incompatible && r.inPlan(dd.Name):
			return false, nil
		case dd.required() && dt != nil && dt.builtin && !dt.enabled:
			return false, nil
		}
	}
	return true, nil
}

// allows reports whether version meets every limit.
func allows(limits []Dep, version string) bool {
	for _, d := range limits {
		if !d.Allows(version) {
			return false
		}
	}
	return true
}
