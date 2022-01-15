// Package main — SENTINEL Legacy Gateway
//
// Architecture diagram component: LEGACY GATEWAY (x86 Industrial)
//   Protocol Translator: Modbus TCP / Modbus RTU → SENTINEL SensorFrame JSON
//   Attestation bridge: AMBER verdict for legacy hardware (no TPM)
//   Trust class: DeviceClass "legacy_gateway", ProvenanceGrade P3 by default
//
// Profibus DP note
// ----------------
// Profibus DP devices are accessed through a hardware Profibus-to-Modbus
// gateway converter (e.g. Hilscher NT100-RE or HMS AnyBus-X gateway).
// From this service's perspective those devices appear as standard Modbus TCP
// slaves — set MODBUS_TCP_ADDRS to the converter address and configure
// SENSOR_CHANNEL_MAP with the appropriate register mappings for each
// Profibus slave address.
//
// Configuration (environment variables)
// ----------------------------------------
//   GATEWAY_DEVICE_ID           Unique gateway device ID (required)
//   MODBUS_TCP_ADDRS            Comma-separated host:port list
//   MODBUS_POLL_INTERVAL_MS     Milliseconds between register polls (default 1000)
//   UPSTREAM_URL                SENTINEL ingest/analyst endpoint
//   UPSTREAM_BATCH_SIZE         Frames per POST (default 32)
//   SENSOR_CHANNEL_MAP          JSON file mapping registers to channels
//   HEALTH_PORT                 HTTP health port (default 9091)
//   DEPLOYMENT_ZONE             Zone label in provenance
//   DEFAULT_PROVENANCE_GRADE    3 (P3) by default for legacy equipment
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)

// ─── Domain types ─────────────────────────────────────────────────────────────

// ModbusRegisterType classifies a register address range.
type ModbusRegisterType string

const (
	RegisterCoil            ModbusRegisterType = "coil"
	RegisterDiscreteInput   ModbusRegisterType = "discrete_input"
	RegisterInputRegister   ModbusRegisterType = "input_register"
	RegisterHoldingRegister ModbusRegisterType = "holding"
)

// SensorChannel maps a Modbus register range to a named sensor channel.
type SensorChannel struct {
	ChannelID       string             `json:"channel_id"`
	SensorID        string             `json:"sensor_id"`
	Modality        string             `json:"modality"`
	RegisterType    ModbusRegisterType `json:"register_type"`
	StartAddress    uint16             `json:"start_address"`
	Count           uint16             `json:"count"`
	ScaleFactor     float64            `json:"scale_factor"`
	Unit            string             `json:"unit"`
	ProvenanceGrade int                `json:"provenance_grade"`
	CalibCertHash   string             `json:"calib_cert_hash"`
}

// SensorReading is the normalised output from one poll.
type SensorReading struct {
	ChannelID  string
	SensorID   string
	Modality   string
	CapturedAt time.Time
	Values     []float64
	Unit       string
	Grade      int
	CertHash   string
	SourceAddr string
}

// SensorFrame is the wire format sent to the upstream ingest endpoint.
// JSON schema must match the Rust edge ingest service.
type SensorFrame struct {
	SensorID    string `json:"sensor_id"`
	Modality    string `json:"modality"`
	CapturedNs  int64  `json:"captured_ns"`
	Payload     []byte `json:"payload"`
	PayloadType string `json:"payload_type"`
	Zone        string `json:"zone,omitempty"`
}

// ─── Configuration ────────────────────────────────────────────────────────────

type GatewayConfig struct {
	DeviceID             string
	ModbusTCPAddrs       []string
	PollIntervalMs       int
	UpstreamURL          string
	UpstreamBatchSize    int
	SensorChannelMapPath string
	HealthPort           int
	DeploymentZone       string
	DefaultGrade         int
}

func configFromEnv() GatewayConfig {
	pollMs, _    := strconv.Atoi(getEnv("MODBUS_POLL_INTERVAL_MS", "1000"))
	batchSize, _ := strconv.Atoi(getEnv("UPSTREAM_BATCH_SIZE", "32"))
	healthPort, _ := strconv.Atoi(getEnv("HEALTH_PORT", "9091"))
	grade, _     := strconv.Atoi(getEnv("DEFAULT_PROVENANCE_GRADE", "3"))

	var tcpAddrs []string
	if v := os.Getenv("MODBUS_TCP_ADDRS"); v != "" {
		for _, a := range strings.Split(v, ",") {
			if t := strings.TrimSpace(a); t != "" {
				tcpAddrs = append(tcpAddrs, t)
			}
		}
	}

	return GatewayConfig{
		DeviceID:             getEnv("GATEWAY_DEVICE_ID", fmt.Sprintf("lgw-%d", time.Now().UnixNano()%1_000_000)),
		ModbusTCPAddrs:       tcpAddrs,
		PollIntervalMs:       pollMs,
		UpstreamURL:          getEnv("UPSTREAM_URL", "http://127.0.0.1:8000"),
		UpstreamBatchSize:    batchSize,
		SensorChannelMapPath: getEnv("SENSOR_CHANNEL_MAP", "sensor_channels.json"),
		HealthPort:           healthPort,
		DeploymentZone:       getEnv("DEPLOYMENT_ZONE", "LEGACY-ZONE"),
		DefaultGrade:         grade,
	}
}

func getEnv(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

// ─── Modbus TCP client ────────────────────────────────────────────────────────
//
// Implements Modbus Application Protocol (MBAP) framing over TCP per
// the Modbus Messaging on TCP/IP specification v1.0b (2004).
//
// MBAP header (7 bytes):
//   TransactionID (2) | ProtocolID=0 (2) | Length (2) | UnitID (1)
//
// Function codes implemented:
//   0x01 Read Coils
//   0x02 Read Discrete Inputs
//   0x03 Read Holding Registers
//   0x04 Read Input Registers

type ModbusTCPClient struct {
	addr   string
	unitID byte
	mu     sync.Mutex
	conn   net.Conn
	txID   uint16
}

func NewModbusTCPClient(addr string, unitID byte) *ModbusTCPClient {
	return &ModbusTCPClient{addr: addr, unitID: unitID}
}

func (c *ModbusTCPClient) connect() error {
	if c.conn != nil {
		return nil
	}
	conn, err := net.DialTimeout("tcp", c.addr, 5*time.Second)
	if err != nil {
		return fmt.Errorf("modbus tcp connect %s: %w", c.addr, err)
	}
	c.conn = conn
	return nil
}

func (c *ModbusTCPClient) disconnect() {
	if c.conn != nil {
		_ = c.conn.Close()
		c.conn = nil
	}
}

// buildMBAP constructs an MBAP-framed Modbus request.
func (c *ModbusTCPClient) buildMBAP(pdu []byte) []byte {
	c.txID++
	length := uint16(1 + len(pdu))
	req := []byte{
		byte(c.txID >> 8), byte(c.txID),
		0x00, 0x00, // protocol identifier (always 0 for Modbus TCP)
		byte(length >> 8), byte(length),
		c.unitID,
	}
	return append(req, pdu...)
}

// readResponse reads the MBAP header + PDU from the connection.
func (c *ModbusTCPClient) readResponse() ([]byte, error) {
	hdr := make([]byte, 7)
	if _, err := readExact(c.conn, hdr); err != nil {
		return nil, fmt.Errorf("read MBAP header: %w", err)
	}
	bodyLen := int(hdr[4])<<8 | int(hdr[5]) - 1 // -1 for unitID already consumed
	body := make([]byte, bodyLen)
	if _, err := readExact(c.conn, body); err != nil {
		return nil, fmt.Errorf("read MBAP body: %w", err)
	}
	return body, nil
}

// ReadRegisters reads `count` 16-bit registers starting at `address`.
// fc: 0x03 = holding registers, 0x04 = input registers.
func (c *ModbusTCPClient) ReadRegisters(fc byte, address, count uint16) ([]uint16, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.connect(); err != nil {
		return nil, err
	}
	_ = c.conn.SetDeadline(time.Now().Add(3 * time.Second))
	defer c.conn.SetDeadline(time.Time{})

	pdu := []byte{fc, byte(address >> 8), byte(address), byte(count >> 8), byte(count)}
	req := c.buildMBAP(pdu)
	if _, err := c.conn.Write(req); err != nil {
		c.disconnect()
		return nil, fmt.Errorf("modbus write: %w", err)
	}
	body, err := c.readResponse()
	if err != nil {
		c.disconnect()
		return nil, err
	}
	if len(body) < 2 {
		return nil, fmt.Errorf("response too short: %d bytes", len(body))
	}
	if body[0]&0x80 != 0 {
		return nil, fmt.Errorf("modbus exception 0x%02x", body[1])
	}
	byteCount := int(body[1])
	if len(body) < 2+byteCount {
		return nil, fmt.Errorf("response data truncated")
	}
	regs := make([]uint16, byteCount/2)
	for i := range regs {
		regs[i] = uint16(body[2+i*2])<<8 | uint16(body[3+i*2])
	}
	return regs, nil
}

// ReadCoils reads `count` coil bits starting at `address` (function code 0x01).
func (c *ModbusTCPClient) ReadCoils(address, count uint16) ([]bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.connect(); err != nil {
		return nil, err
	}
	_ = c.conn.SetDeadline(time.Now().Add(3 * time.Second))
	defer c.conn.SetDeadline(time.Time{})

	pdu := []byte{0x01, byte(address >> 8), byte(address), byte(count >> 8), byte(count)}
	if _, err := c.conn.Write(c.buildMBAP(pdu)); err != nil {
		c.disconnect()
		return nil, err
	}
	body, err := c.readResponse()
	if err != nil {
		c.disconnect()
		return nil, err
	}
	if len(body) < 2 {
		return nil, fmt.Errorf("coil response too short")
	}
	if body[0]&0x80 != 0 {
		return nil, fmt.Errorf("modbus coil exception 0x%02x", body[1])
	}
	bits := make([]bool, count)
	for i := uint16(0); i < count; i++ {
		bits[i] = (body[2+i/8]>>(i%8))&1 == 1
	}
	return bits, nil
}

// ─── Sensor channel loader ────────────────────────────────────────────────────

func loadSensorChannels(path string) ([]SensorChannel, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		slog.Warn("sensor_channels.json not found — using built-in defaults", "path", path)
		return defaultSensorChannels(), nil
	}
	var channels []SensorChannel
	if err := json.Unmarshal(data, &channels); err != nil {
		return nil, fmt.Errorf("parse sensor channel map: %w", err)
	}
	return channels, nil
}

func defaultSensorChannels() []SensorChannel {
	return []SensorChannel{
		{
			ChannelID: "ch-temp-01", SensorID: "LEGACY-TEMP-01",
			Modality: "environmental", RegisterType: RegisterInputRegister,
			StartAddress: 0x0000, Count: 1, ScaleFactor: 0.1, Unit: "°C", ProvenanceGrade: 3,
		},
		{
			ChannelID: "ch-pressure-01", SensorID: "LEGACY-PRES-01",
			Modality: "environmental", RegisterType: RegisterInputRegister,
			StartAddress: 0x0002, Count: 1, ScaleFactor: 0.01, Unit: "bar", ProvenanceGrade: 3,
		},
		{
			ChannelID: "ch-motion-01", SensorID: "LEGACY-PIR-01",
			Modality: "acoustic", RegisterType: RegisterCoil,
			StartAddress: 0x0000, Count: 1, ScaleFactor: 1.0, Unit: "bool", ProvenanceGrade: 3,
		},
	}
}

// ─── Poller ───────────────────────────────────────────────────────────────────

type Poller struct {
	cfg      GatewayConfig
	channels []SensorChannel
	client   *ModbusTCPClient
	Readings chan SensorReading
}

func NewPoller(cfg GatewayConfig, channels []SensorChannel, addr string) *Poller {
	return &Poller{
		cfg:      cfg,
		channels: channels,
		client:   NewModbusTCPClient(addr, 1),
		Readings: make(chan SensorReading, 512),
	}
}

func (p *Poller) Run(ctx context.Context) {
	ticker := time.NewTicker(time.Duration(p.cfg.PollIntervalMs) * time.Millisecond)
	defer ticker.Stop()
	slog.Info("Modbus poller started", "addr", p.client.addr, "channels", len(p.channels))
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			p.poll()
		}
	}
}

func (p *Poller) poll() {
	now := time.Now().UTC()
	for _, ch := range p.channels {
		grade := ch.ProvenanceGrade
		if grade == 0 {
			grade = p.cfg.DefaultGrade
		}
		var values []float64

		switch ch.RegisterType {
		case RegisterInputRegister:
			regs, err := p.client.ReadRegisters(0x04, ch.StartAddress, ch.Count)
			if err != nil {
				slog.Warn("input register read failed", "channel", ch.ChannelID, "err", err)
				continue
			}
			for _, r := range regs {
				values = append(values, float64(r)*ch.ScaleFactor)
			}
		case RegisterHoldingRegister:
			regs, err := p.client.ReadRegisters(0x03, ch.StartAddress, ch.Count)
			if err != nil {
				slog.Warn("holding register read failed", "channel", ch.ChannelID, "err", err)
				continue
			}
			for _, r := range regs {
				values = append(values, float64(r)*ch.ScaleFactor)
			}
		case RegisterCoil, RegisterDiscreteInput:
			coils, err := p.client.ReadCoils(ch.StartAddress, ch.Count)
			if err != nil {
				slog.Warn("coil read failed", "channel", ch.ChannelID, "err", err)
				continue
			}
			for _, b := range coils {
				v := 0.0
				if b {
					v = 1.0
				}
				values = append(values, v)
			}
		}

		p.Readings <- SensorReading{
			ChannelID:  ch.ChannelID,
			SensorID:   ch.SensorID,
			Modality:   ch.Modality,
			CapturedAt: now,
			Values:     values,
			Unit:       ch.Unit,
			Grade:      grade,
			CertHash:   ch.CalibCertHash,
			SourceAddr: p.client.addr,
		}
	}
}

// ─── Translator ───────────────────────────────────────────────────────────────

// translate converts a SensorReading to the upstream SensorFrame wire format.
// The attestation verdict is set to AMBER for all legacy hardware — physically
// trusted but without TPM software attestation capability.
func translate(r SensorReading, zone string) (SensorFrame, error) {
	payload := map[string]interface{}{
		"channel_id":  r.ChannelID,
		"sensor_id":   r.SensorID,
		"modality":    r.Modality,
		"values":      r.Values,
		"unit":        r.Unit,
		"source_addr": r.SourceAddr,
		"attestation": map[string]interface{}{
			// AMBER: physically trusted legacy equipment, no TPM attestation
			"verdict":          "AMBER",
			"reason":           "legacy_no_tpm",
			"cert_hash":        r.CertHash,
			"provenance_grade": r.Grade,
		},
	}
	payloadBytes, err := json.Marshal(payload)
	if err != nil {
		return SensorFrame{}, err
	}
	return SensorFrame{
		SensorID:    r.SensorID,
		Modality:    r.Modality,
		CapturedNs:  r.CapturedAt.UnixNano(),
		Payload:     payloadBytes,
		PayloadType: "modbus_translated",
		Zone:        zone,
	}, nil
}

// ─── Upstream forwarder ───────────────────────────────────────────────────────

type UpstreamForwarder struct {
	cfg    GatewayConfig
	client *http.Client
	mu     sync.Mutex
	buf    []SensorFrame
}

func NewUpstreamForwarder(cfg GatewayConfig) *UpstreamForwarder {
	return &UpstreamForwarder{
		cfg:    cfg,
		client: &http.Client{Timeout: 10 * time.Second},
	}
}

func (f *UpstreamForwarder) Enqueue(frame SensorFrame) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.buf = append(f.buf, frame)
}

func (f *UpstreamForwarder) Run(ctx context.Context) {
	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			f.flush()
		}
	}
}

func (f *UpstreamForwarder) flush() {
	f.mu.Lock()
	if len(f.buf) == 0 {
		f.mu.Unlock()
		return
	}
	batch := f.buf
	f.buf = nil
	f.mu.Unlock()

	for i := 0; i < len(batch); i += f.cfg.UpstreamBatchSize {
		end := i + f.cfg.UpstreamBatchSize
		if end > len(batch) {
			end = len(batch)
		}
		chunk := batch[i:end]
		body, err := json.Marshal(map[string]interface{}{
			"device_id":  f.cfg.DeviceID,
			"batch_size": len(chunk),
			"envelopes":  chunk,
		})
		if err != nil {
			slog.Error("marshal upstream batch", "err", err)
			continue
		}
		url := strings.TrimRight(f.cfg.UpstreamURL, "/") + "/api/v1/ingest/batch"
		resp, err := f.client.Post(url, "application/json", bytes.NewReader(body))
		if err != nil {
			slog.Warn("upstream post failed — re-queuing", "err", err)
			f.mu.Lock()
			f.buf = append(chunk, f.buf...)
			f.mu.Unlock()
			return
		}
		resp.Body.Close()
		if resp.StatusCode >= 300 {
			slog.Warn("upstream non-2xx", "status", resp.StatusCode)
		} else {
			slog.Debug("batch forwarded", "count", len(chunk))
		}
	}
}

// ─── Health ───────────────────────────────────────────────────────────────────

func serveHealth(port int) {
	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"status":"healthy","service":"sentinel-legacy-gateway"}`)
	})
	addr := fmt.Sprintf(":%d", port)
	slog.Info("Health endpoint listening", "addr", addr)
	if err := http.ListenAndServe(addr, mux); err != nil {
		slog.Error("health server", "err", err)
	}
}

// ─── I/O helpers ──────────────────────────────────────────────────────────────

// readExact reads exactly len(buf) bytes into buf, retrying on short reads.
func readExact(r net.Conn, buf []byte) (int, error) {
	total := 0
	for total < len(buf) {
		n, err := r.Read(buf[total:])
		total += n
		if err != nil {
			return total, err
		}
	}
	return total, nil
}

// ─── Main ─────────────────────────────────────────────────────────────────────

func main() {
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{
		Level: slog.LevelInfo,
	})))

	cfg := configFromEnv()
	slog.Info("SENTINEL Legacy Gateway starting",
		"device_id", cfg.DeviceID,
		"zone", cfg.DeploymentZone,
		"upstream", cfg.UpstreamURL,
	)

	channels, err := loadSensorChannels(cfg.SensorChannelMapPath)
	if err != nil {
		slog.Error("load sensor channels", "err", err)
		os.Exit(1)
	}
	slog.Info("Sensor channels loaded", "count", len(channels))

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	fwd := NewUpstreamForwarder(cfg)
	go fwd.Run(ctx)

	if len(cfg.ModbusTCPAddrs) == 0 {
		slog.Warn("No MODBUS_TCP_ADDRS configured — running in no-op health-check mode")
	}

	for _, addr := range cfg.ModbusTCPAddrs {
		poller := NewPoller(cfg, channels, addr)
		go poller.Run(ctx)
		go func(p *Poller) {
			for reading := range p.Readings {
				frame, err := translate(reading, cfg.DeploymentZone)
				if err != nil {
					slog.Warn("translate failed", "channel", reading.ChannelID, "err", err)
					continue
				}
				fwd.Enqueue(frame)
			}
		}(poller)
		slog.Info("Modbus TCP poller spawned", "addr", addr)
	}

	go serveHealth(cfg.HealthPort)
	slog.Info("Legacy Gateway operational")

	// Block until context cancelled or process killed
	<-ctx.Done()
}
