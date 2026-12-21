package rpccompat

// OnSubscribed sets a function the bridge calls after it registers a subscription.
func (bridge *Bridge) OnSubscribed(callback func()) {
	bridge.onSubscribed = callback
}
