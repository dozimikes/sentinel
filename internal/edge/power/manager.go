// Package power implements the SENTINEL Edge Node Power Manager.
//
// Architecture diagram component: POWER MANAGER (UPS, graceful shutdown, sleep)
//
// Responsibilities:
//   - UPS state monitoring: tracks battery level, charge state, and estimated
//     runtime from any UPS that exposes a status interface.
//   - Graceful shutdown sequencing: when power is lost or battery is critically
//     low, issues a prioritised shutdown sequence (flush evidence queue → sign
//     checkpoint → persist state → shutdown inference → OS shutdown).
//   - Sleep/wake scheduling: puts the node into low-power sleep during defined
//     quiet windows, waking for scheduled observation windows.
//   - Power budget enforcement: measures and limits inference workload power
//     draw when running on battery to extend mission duration.
//   - State change notification: fires callbacks so the edge state machine
//     can transition to DEGRADED or DISCONNECTED on power events.
package power

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"
)

// ─── Domain types ─────────────────────────────────────────────────────────────

// ChargeState describes the UPS power source status.
type ChargeState string

const (
	// ChargeOnMains indicates mains power is supplying the node.
	ChargeOnMains ChargeState = "ON_MAINS"
	// ChargeOnBattery indicates the UPS is discharging (mains lost).
	ChargeOnBattery ChargeState = "ON_BATTERY"
	// ChargeLow is issued when battery drops below LowBatteryThresholdPct.
	ChargeLow ChargeState = "BATTERY_LOW"
	// ChargeCritical is issued when battery drops below CriticalThresholdPct.
	ChargeCritical ChargeState = "BATTERY_CRITICAL"
	// ChargeUnknown is the initial state before first UPS poll.
	ChargeUnknown ChargeState = "UNKNOWN"
)

// UPSStatus is a snapshot of the UPS state.
type UPSStatus struct {
	ChargeState        ChargeState
	BatteryLevelPct    float64
	EstimatedRuntimeMin float64
	InputVoltage       float64
	OutputVoltage      float64
	LoadPct            float64
	LastUpdated        time.Time
}

// ShutdownPhase labels each step in the graceful shutdown sequence.
type ShutdownPhase string

const (
	PhaseFlushEvidence   ShutdownPhase = "flush_evidence_queue"
	PhaseSignCheckpoint  ShutdownPhase = "sign_checkpoint"
	PhasePersistState    ShutdownPhase = "persist_state"
	PhaseStopInference   ShutdownPhase = "stop_inference"
	PhaseOSShutdown      ShutdownPhase = "os_shutdown"
)

// ShutdownEvent is passed to shutdown handler callbacks.
type ShutdownEvent struct {
	Phase      ShutdownPhase
	Reason     string
	InitiatedAt time.Time
}

// PowerEvent is fired when the charge state changes.
type PowerEvent struct {
	Previous   ChargeState
	Current    ChargeState
	BatteryPct float64
	Timestamp  time.Time
}

// SleepWindow defines a recurring low-power window.
type SleepWindow struct {
	// StartHourUTC and EndHourUTC are hours in [0,23].
	StartHourUTC int
	EndHourUTC   int
	// Days: bit mask, bit 0 = Sunday, bit 6 = Saturday. 0x7F = every day.
	DayMask uint8
	// WakeBeforeWindowMin: wake this many minutes before the next observation window.
	WakeBeforeWindowMin int
}

// ─── UPSAdapter interface ─────────────────────────────────────────────────────

// UPSAdapter is the interface implemented by hardware-specific UPS drivers
// (NUT, USB HID, SNMP, serial).  The MemoryUPSAdapter is used in testing and
// on nodes without a real UPS.
type UPSAdapter interface {
	Poll(ctx context.Context) (UPSStatus, error)
}

// ─── MemoryUPSAdapter — test / simulation ─────────────────────────────────────

// MemoryUPSAdapter simulates a UPS for testing and for nodes with no physical UPS.
type MemoryUPSAdapter struct {
	mu     sync.Mutex
	status UPSStatus
}

// NewMemoryUPSAdapter creates a simulated UPS in full-charge mains state.
func NewMemoryUPSAdapter() *MemoryUPSAdapter {
	return &MemoryUPSAdapter{
		status: UPSStatus{
			ChargeState:         ChargeOnMains,
			BatteryLevelPct:     100.0,
			EstimatedRuntimeMin: 60.0,
			InputVoltage:        230.0,
			OutputVoltage:       230.0,
			LoadPct:             35.0,
			LastUpdated:         time.Now().UTC(),
		},
	}
}

// Poll returns the current simulated UPS status.
func (a *MemoryUPSAdapter) Poll(_ context.Context) (UPSStatus, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.status.LastUpdated = time.Now().UTC()
	return a.status, nil
}

// SetStatus updates the simulated UPS state (used in tests and chaos scenarios).
func (a *MemoryUPSAdapter) SetStatus(s UPSStatus) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.status = s
}

// SimulatePowerLoss simulates a mains power failure at the given battery level.
func (a *MemoryUPSAdapter) SimulatePowerLoss(batteryPct, runtimeMin float64) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.status.ChargeState = ChargeOnBattery
	a.status.BatteryLevelPct = batteryPct
	a.status.EstimatedRuntimeMin = runtimeMin
	a.status.InputVoltage = 0
}

// SimulatePowerRestore simulates mains power restoration.
func (a *MemoryUPSAdapter) SimulatePowerRestore() {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.status.ChargeState = ChargeOnMains
	a.status.BatteryLevelPct = 100.0
	a.status.EstimatedRuntimeMin = 60.0
	a.status.InputVoltage = 230.0
}

// ─── Manager ──────────────────────────────────────────────────────────────────

// Config holds power manager configuration.
type Config struct {
	// PollInterval is how often the UPS adapter is polled.
	PollInterval time.Duration
	// LowBatteryThresholdPct triggers a ChargeLow event.
	LowBatteryThresholdPct float64
	// CriticalThresholdPct triggers a ChargeCritical event and initiates
	// graceful shutdown.
	CriticalThresholdPct float64
	// BatteryPowerBudgetWatts limits inference workload when on battery.
	BatteryPowerBudgetWatts float64
	// ShutdownTimeout is the maximum time allowed for the graceful shutdown
	// sequence before a forced shutdown is issued.
	ShutdownTimeout time.Duration
	// SleepWindows lists recurring low-power windows.
	SleepWindows []SleepWindow
}

// DefaultConfig returns a safe default configuration.
func DefaultConfig() Config {
	return Config{
		PollInterval:            30 * time.Second,
		LowBatteryThresholdPct:  30.0,
		CriticalThresholdPct:    10.0,
		BatteryPowerBudgetWatts: 15.0,
		ShutdownTimeout:         2 * time.Minute,
	}
}

// Manager monitors power state and orchestrates graceful shutdown.
type Manager struct {
	mu      sync.RWMutex
	cfg     Config
	adapter UPSAdapter

	current            UPSStatus
	lastState          ChargeState
	shutdownInProgress bool

	// Event subscribers
	powerSubs    []func(PowerEvent)
	shutdownSubs []func(ShutdownEvent)

	// Shutdown handlers registered in priority order (index 0 = first to run).
	shutdownHandlers []shutdownHandler
}

type shutdownHandler struct {
	phase   ShutdownPhase
	handler func(ctx context.Context) error
}

// New creates a power manager.  Call Run() to start the monitor loop.
func New(cfg Config, adapter UPSAdapter) *Manager {
	if adapter == nil {
		adapter = NewMemoryUPSAdapter()
	}
	if cfg.PollInterval == 0 {
		cfg.PollInterval = 30 * time.Second
	}
	if cfg.LowBatteryThresholdPct == 0 {
		cfg.LowBatteryThresholdPct = 30
	}
	if cfg.CriticalThresholdPct == 0 {
		cfg.CriticalThresholdPct = 10
	}
	if cfg.ShutdownTimeout == 0 {
		cfg.ShutdownTimeout = 2 * time.Minute
	}
	return &Manager{
		cfg:       cfg,
		adapter:   adapter,
		lastState: ChargeUnknown,
	}
}

// OnPowerEvent registers a callback invoked when the charge state changes.
func (m *Manager) OnPowerEvent(fn func(PowerEvent)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.powerSubs = append(m.powerSubs, fn)
}

// OnShutdown registers a callback invoked at each phase of the graceful
// shutdown sequence.
func (m *Manager) OnShutdown(fn func(ShutdownEvent)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.shutdownSubs = append(m.shutdownSubs, fn)
}

// RegisterShutdownHandler registers a phase handler for the graceful shutdown
// sequence.  Handlers are called in the order they are registered.
func (m *Manager) RegisterShutdownHandler(phase ShutdownPhase, fn func(ctx context.Context) error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.shutdownHandlers = append(m.shutdownHandlers, shutdownHandler{phase: phase, handler: fn})
}

// Status returns the most recent UPS status snapshot.
func (m *Manager) Status() UPSStatus {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.current
}

// Run starts the UPS monitor loop.  It blocks until ctx is cancelled.
func (m *Manager) Run(ctx context.Context) {
	ticker := time.NewTicker(m.cfg.PollInterval)
	defer ticker.Stop()
	// Poll immediately on start
	m.poll(ctx)
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			m.poll(ctx)
		}
	}
}

// TriggerGracefulShutdown initiates the graceful shutdown sequence immediately.
// reason is a human-readable explanation (e.g. "battery_critical", "operator_requested").
func (m *Manager) TriggerGracefulShutdown(ctx context.Context, reason string) error {
	m.mu.Lock()
	if m.shutdownInProgress {
		m.mu.Unlock()
		return errors.New("shutdown already in progress")
	}
	m.shutdownInProgress = true
	handlers := make([]shutdownHandler, len(m.shutdownHandlers))
	copy(handlers, m.shutdownHandlers)
	subs := make([]func(ShutdownEvent), len(m.shutdownSubs))
	copy(subs, m.shutdownSubs)
	m.mu.Unlock()

	shutCtx, cancel := context.WithTimeout(ctx, m.cfg.ShutdownTimeout)
	defer cancel()

	defaultPhases := []ShutdownPhase{
		PhaseFlushEvidence,
		PhaseSignCheckpoint,
		PhasePersistState,
		PhaseStopInference,
		PhaseOSShutdown,
	}

	// Build a phase map from registered handlers
	phaseMap := make(map[ShutdownPhase]func(context.Context) error)
	for _, h := range handlers {
		phaseMap[h.phase] = h.handler
	}

	now := time.Now().UTC()
	for _, phase := range defaultPhases {
		evt := ShutdownEvent{Phase: phase, Reason: reason, InitiatedAt: now}
		for _, sub := range subs {
			sub(evt)
		}
		if fn, ok := phaseMap[phase]; ok {
			if err := fn(shutCtx); err != nil {
				// Non-fatal for most phases — log and continue
				_ = err
			}
		}
	}
	return nil
}

// InBudget returns true if the current power draw is within the battery
// power budget.  loadWatts is the measured inference workload draw.
func (m *Manager) InBudget(loadWatts float64) bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.current.ChargeState == ChargeOnMains {
		return true // no budget constraint on mains
	}
	return loadWatts <= m.cfg.BatteryPowerBudgetWatts
}

// InSleepWindow returns true if the current UTC time falls within any
// registered sleep window.
func (m *Manager) InSleepWindow() bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	now := time.Now().UTC()
	hour := now.Hour()
	weekday := int(now.Weekday()) // 0 = Sunday
	for _, w := range m.cfg.SleepWindows {
		if w.DayMask&(1<<uint(weekday)) == 0 {
			continue
		}
		if w.StartHourUTC <= w.EndHourUTC {
			if hour >= w.StartHourUTC && hour < w.EndHourUTC {
				return true
			}
		} else {
			// Wraps midnight
			if hour >= w.StartHourUTC || hour < w.EndHourUTC {
				return true
			}
		}
	}
	return false
}

// ─── Internal ─────────────────────────────────────────────────────────────────

func (m *Manager) poll(ctx context.Context) {
	status, err := m.adapter.Poll(ctx)
	if err != nil {
		return
	}

	// Classify charge state by battery level thresholds
	if status.ChargeState == ChargeOnBattery {
		if status.BatteryLevelPct <= m.cfg.CriticalThresholdPct {
			status.ChargeState = ChargeCritical
		} else if status.BatteryLevelPct <= m.cfg.LowBatteryThresholdPct {
			status.ChargeState = ChargeLow
		}
	}

	m.mu.Lock()
	prev := m.lastState
	m.current = status
	m.lastState = status.ChargeState
	subs := make([]func(PowerEvent), len(m.powerSubs))
	copy(subs, m.powerSubs)
	m.mu.Unlock()

	// Fire power events on state change
	if prev != status.ChargeState {
		evt := PowerEvent{
			Previous:   prev,
			Current:    status.ChargeState,
			BatteryPct: status.BatteryLevelPct,
			Timestamp:  time.Now().UTC(),
		}
		for _, sub := range subs {
			sub(evt)
		}
		// Initiate graceful shutdown on critical battery
		if status.ChargeState == ChargeCritical {
			go func() {
				_ = m.TriggerGracefulShutdown(ctx, fmt.Sprintf(
					"battery_critical_%.1f_pct", status.BatteryLevelPct,
				))
			}()
		}
	}
}

// shutdownInProgress is a field that needs to be readable without a lock
// getter — exposing it as a method.
func (m *Manager) ShutdownInProgress() bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.shutdownInProgress
}
