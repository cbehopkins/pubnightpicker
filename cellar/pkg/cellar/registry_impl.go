package cellar

import "errors"

// MemoryRegistry is an in-memory handler registry.
// That is, it stores handler registrations in memory
// This relies upon the application to register handlers at startup.
// Which is the design intent - so there is no need to persist this registration if you do your job right
type MemoryRegistry struct {
	registrations map[HandlerName]Registration
	frozen        bool
}

// NewMemoryRegistry creates a mutable in-memory registry.
func NewMemoryRegistry() *MemoryRegistry {
	return &MemoryRegistry{registrations: make(map[HandlerName]Registration)}
}

// Register stores a registration by handler name.
func (r *MemoryRegistry) Register(name HandlerName, registration Registration) error {
	if r.frozen {
		return ErrRegistryFrozen
	}
	return r.register(name, registration)
}

// RegisterRuntime adds a handler after startup. This is for app-owned
// reconciliation of dynamically named durable timers, not general late setup.
func (r *MemoryRegistry) RegisterRuntime(name HandlerName, registration Registration) error {
	return r.register(name, registration)
}

// RebindRuntime replaces a process-local registration while preserving the durable timer cell.
func (r *MemoryRegistry) RebindRuntime(name HandlerName, registration Registration) error {
	if name == "" {
		return ErrHandlerNameRequired
	}
	if registration == nil {
		return ErrRegistrationNil
	}
	r.registrations[name] = registration
	return nil
}

func (r *MemoryRegistry) register(name HandlerName, registration Registration) error {
	if name == "" {
		return ErrHandlerNameRequired
	}
	if registration == nil {
		return ErrRegistrationNil
	}
	if _, exists := r.registrations[name]; exists {
		return ErrHandlerAlreadyRegistered
	}
	r.registrations[name] = registration
	return nil
}

// Lookup returns the registration for the requested handler name.
func (r *MemoryRegistry) Lookup(name HandlerName) (Registration, bool) {
	registration, ok := r.registrations[name]
	return registration, ok
}

// Freeze prevents further registration changes.
func (r *MemoryRegistry) Freeze() {
	r.frozen = true
}

var (
	ErrRegistryFrozen           = errors.New("registry is frozen")
	ErrRegistrationNil          = errors.New("registration is nil")
	ErrHandlerNameRequired      = errors.New("handler name is required")
	ErrHandlerAlreadyRegistered = errors.New("handler is already registered")
)
