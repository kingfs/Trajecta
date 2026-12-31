package queue

// Backend is the complete async messaging surface a deployment wires into
// serve: task queues, durable events, and ephemeral notifications. Backends
// must keep the three classes isolated; a task cannot be published on an event
// topic and an event cannot be consumed as a task.
//
// Broker.Close closes all three. StatsProvider is optional and exposed
// separately so a backend can support messaging without claiming live queue
// statistics.
type Backend interface {
	Broker
	EventBus
	Notifier
}
