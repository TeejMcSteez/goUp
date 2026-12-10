// Package types holds the data structures shared between the monitor,
// store, triggers and server packages.
package types

import (
	"sync"
	"time"
)

// Service data from GetServiceData
type ServiceData struct {
	ServiceURL          string    `json:"url"`
	ServiceName         string    `json:"name"`
	ServiceDescription  string    `json:"description"`
	ServiceHTTPResponse string    `json:"response"`
	ServiceAPIResponse  string    `json:"data"`
	ServiceResponseTime int64     `json:"response_time"`
	Timestamp           time.Time `json:"timestamp"`
	Error               bool      `json:"error"`
	Active              bool      `json:"active"`
	SkipInsecure        bool      `json:"skip_insecure"`
}

type ServiceResponse struct {
	AllServices  []ServiceData `json:"services"`
	DownServices []ServiceData `json:"downed_services"`
	TlsData      []TlsStatus   `json:"tls_status"`
}

type ServiceResponseTime struct {
	Svc          ServiceData `json:"service_data"`
	ResponseTime string      `json:"response_time"`
}

// Shared paramters used in scheduler
type ScheduleParameters struct {
	Span     *int
	Interval *string
	Mux      *sync.RWMutex
}

// Average data for frontend graph
type AverageData struct {
	Name    string  `json:"name"`
	Average float64 `json:"average"`
}

type DatabaseSizePayload struct {
	Size int64 `json:"size_string"`
}

type TlsStatus struct {
	ServiceName  string    `json:"service_name"`
	Fingerprint  string    `json:"fingerprint"`
	Not_after    time.Time `json:"not_after"`
	Subject      string    `json:"subject"`
	Issuer       string    `json:"issuer"`
	Is_expired   bool      `json:"is_expired"`
	Chain        string    `json:"chain"`
	First_seen   time.Time `json:"first_seen"`
	Last_checked time.Time `json:"last_checked"`
}

type CertJSON struct {
	Subject  string    `json:"subject"`
	Issuer   string    `json:"issuer"`
	NotAfter time.Time `json:"not_after"`
	IsCA     bool      `json:"is_ca"`
}

type ResponseTimePayload struct {
	Typ   byte
	Names []string
	Ts    []uint32
	Cols  [][]uint32
	// sequence is currently unused
	// Keeping to allow for more effecient/smart
	// indexing on payloads
	Seq     uint32
	MaxRows int
}

// ResponseTimePayload frame types.
const (
	FrameSnapshot byte = 0
	FrameAppend   byte = 1
)
