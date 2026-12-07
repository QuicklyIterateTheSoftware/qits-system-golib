// Package systemgolib is the root of qits-system-golib, the Go client for
// qits-system's lease APIs. The code is in the sub-packages:
//
//	leases        the client: leases, work volumes, targets
//	targetevents  the events TargetLeaseChanged and TargetLoginChanged
//	leasepact     for tests only: the consumer pact with qits-system
//
// The module path is qits.<QITS_DOMAIN>/qits-system-golib. The domain is
// written only in go.mod and in import paths; modulepath_test.go keeps it
// that way.
package systemgolib
