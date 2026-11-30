package game

// ContainerUp reports whether the world's game container is up as last
// seen: running, or being restarted by Docker's restart policy. A crashed
// game whose container is up has no game to take a change, and a file
// written then may be one the game keeps (SPEC 7.6, 8.3). It makes no
// Docker call.
func (c *Controller) ContainerUp(id string) bool {
	w := c.world(id)
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.dockerStatus == "running" || w.dockerStatus == "restarting"
}
