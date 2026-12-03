package telemetry

// Read returns a pushed series' current figure: a counter's or gauge's
// value, or a histogram's count of observations. labels must match the
// series exactly. A series not yet written reads 0. It is for tests in
// packages that must not import the Prometheus library.
func Read(name string, labels map[string]string) float64 {
	// A failing collector leaves only its own families out.
	families, _ := registry.Gather()
	for _, f := range families {
		if f.GetName() != name {
			continue
		}
		for _, m := range f.GetMetric() {
			if len(m.GetLabel()) != len(labels) {
				continue
			}
			match := true
			for _, l := range m.GetLabel() {
				if v, ok := labels[l.GetName()]; !ok || v != l.GetValue() {
					match = false
					break
				}
			}
			if !match {
				continue
			}
			switch {
			case m.Counter != nil:
				return m.GetCounter().GetValue()
			case m.Gauge != nil:
				return m.GetGauge().GetValue()
			case m.Histogram != nil:
				return float64(m.GetHistogram().GetSampleCount())
			}
		}
	}
	return 0
}
