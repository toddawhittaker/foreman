package world

import "os"

// changeableNow reads world.json for a write as the write's last step
// before the file changes, refusing a world a newer Foreman wrote
// (SPEC 5.1). Reading it last, rather than once before the work, catches a
// world.json swapped in while the write was prepared.
func (m *Manager) changeableNow(root *os.Root) error {
	if m.beforeNewerCheck != nil {
		m.beforeNewerCheck()
	}
	_, err := readChangeable(root)
	return err
}
