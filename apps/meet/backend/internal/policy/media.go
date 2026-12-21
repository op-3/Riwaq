package policy

import (
	"slices"

	"riwaq/meet/internal/live"
)

// Media is how meetings carry sound and video: the connection modes allowed and the quality limits.
type Media struct {
	Allowed          []string `json:"allowed"` // direct, host, sfu
	Default          string   `json:"default"` // auto, direct, host, sfu
	OrganizerChooses bool     `json:"organizerChooses"`
	// The most people for each mode that Automatic uses; set from the measured benchmarks.
	DirectMax int `json:"directMax"`
	HostMax   int `json:"hostMax"`
	// What a device must have to forward for the others in host-device mode.
	HostMinCores      int  `json:"hostMinCores"`
	HostMinUplinkKbps int  `json:"hostMinUplinkKbps"`
	HostStreamKbps    int  `json:"hostStreamKbps"`
	HostOnBattery     bool `json:"hostOnBattery"`
	HostMobile        bool `json:"hostMobile"`
	// Quality.
	CameraHeight    int  `json:"cameraHeight"` // 360, 540, 720, 1080
	ScreenHeight    int  `json:"screenHeight"`
	ScreenFPS       int  `json:"screenFps"`
	Simulcast       bool `json:"simulcast"`
	AudioFirst      bool `json:"audioFirst"`
	MaxUploadKbps   int  `json:"maxUploadKbps"`
	NoiseReduction  bool `json:"noiseReduction"`
	BackgroundsBlur bool `json:"backgroundsBlur"`
}

// DefaultMedia is where a new installation starts. Host-device mode is a planned capability behind this switch,
// off until an administrator allows it.
func DefaultMedia() Media {
	return Media{
		Allowed: []string{"direct", "sfu"}, Default: "auto", DirectMax: 2, HostMax: 4,
		HostMinCores: 4, HostMinUplinkKbps: 5000, HostStreamKbps: 800,
		CameraHeight: 720, ScreenHeight: 1080, ScreenFPS: 15, Simulcast: true, AudioFirst: true, MaxUploadKbps: 2500,
		NoiseReduction: true, BackgroundsBlur: true,
	}
}

func (m *Media) Problems() map[string]string {
	bad := map[string]string{}
	if len(m.Allowed) == 0 {
		bad["allowed"] = "no_mode_allowed"
	}
	for _, a := range m.Allowed {
		if !oneOf(a, "direct", "host", "sfu") {
			bad["allowed"] = "Not a connection mode."
		}
	}
	if !oneOf(m.Default, "auto", "direct", "host", "sfu") || m.Default != "auto" && !slices.Contains(m.Allowed, m.Default) {
		bad["default"] = "Choose Automatic or an allowed mode."
	}
	if m.DirectMax < 2 || m.DirectMax > 4 {
		bad["directMax"] = "Between 2 and 4."
	}
	if m.HostMax < 3 || m.HostMax > 8 {
		bad["hostMax"] = "Between 3 and 8."
	}
	if m.HostMinCores < 2 || m.HostMinCores > 64 || m.HostMinUplinkKbps < 1000 || m.HostStreamKbps < 150 || m.HostStreamKbps > 4000 {
		bad["host"] = "Outside the possible range."
	}
	if !slices.Contains([]int{360, 540, 720, 1080}, m.CameraHeight) {
		bad["cameraHeight"] = "Choose a quality."
	}
	if !slices.Contains([]int{720, 1080, 1440}, m.ScreenHeight) || !slices.Contains([]int{5, 10, 15, 30}, m.ScreenFPS) {
		bad["screen"] = "Choose a quality."
	}
	if m.MaxUploadKbps < 300 || m.MaxUploadKbps > 8000 {
		bad["maxUploadKbps"] = "Between 0.3 and 8 Mbps."
	}
	return bad
}

// Live is the media policy the rooms decide with, for a meeting whose organizer chose a mode (auto, or one mode
// when organizers may choose).
func (m *Media) Live(chosen string) (live.MediaPolicy, live.HostPolicy) {
	var allowed []live.Mode
	for _, a := range m.Allowed {
		allowed = append(allowed, live.Mode(a))
	}
	def := m.Default
	if m.OrganizerChooses && chosen != "" && (chosen == "auto" || slices.Contains(m.Allowed, chosen)) {
		def = chosen
	}
	return live.MediaPolicy{Allowed: allowed, Default: def, DirectMax: m.DirectMax, HostMax: m.HostMax},
		live.HostPolicy{MinCores: m.HostMinCores, MinUplinkKbps: m.HostMinUplinkKbps, StreamKbps: m.HostStreamKbps,
			OnBattery: m.HostOnBattery, Mobile: m.HostMobile}
}
