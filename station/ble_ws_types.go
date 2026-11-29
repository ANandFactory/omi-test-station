package station

import "encoding/json"

// BLE WebSocket message types — strongly typed protocol between Go and Python bridge.
//
// Single WebSocket connection. Every request carries a unique ID.
// Responses reference the same ID. Notifications are unsolicited push messages.

// Request types (Go → Bridge)
const (
	WSMsgScan        = "scan"
	WSMsgConnect     = "connect"
	WSMsgDisconnect  = "disconnect"
	WSMsgServices    = "services"
	WSMsgRead        = "read"
	WSMsgWrite       = "write"
	WSMsgNotifyStart = "notify_start"
	WSMsgNotifyStop  = "notify_stop"
	WSMsgPair        = "pair"
	WSMsgAudioPlay   = "audio_play"
	WSMsgAudioStop   = "audio_stop"
	WSMsgAudioStatus = "audio_status"
)

// Response types (Bridge → Go)
const (
	WSMsgScanResult     = "scan_result"
	WSMsgConnected      = "connected"
	WSMsgDisconnected   = "disconnected"
	WSMsgServicesResult = "services_result"
	WSMsgReadResult     = "read_result"
	WSMsgWriteResult    = "write_result"
	WSMsgNotifyStarted  = "notify_started"
	WSMsgNotifyStopped  = "notify_stopped"
	WSMsgNotification       = "notification"
	WSMsgAudioPlayResult    = "audio_play_result"
	WSMsgAudioStopResult    = "audio_stop_result"
	WSMsgAudioStatusResult  = "audio_status_result"
	WSMsgError              = "error"
)

// WSEnvelope is the wire format for all WebSocket messages.
type WSEnvelope struct {
	Type string          `json:"type"`
	ID   string          `json:"id,omitempty"`
	Data json.RawMessage `json:"data,omitempty"`
}

// --- Request payloads ---

type WSScanReq struct {
	Timeout int `json:"timeout"`
}

type WSConnectReq struct {
	Address string `json:"address"`
}

type WSHandleReq struct {
	Handle string `json:"handle"`
}

type WSReadReq struct {
	Handle string `json:"handle"`
	UUID   string `json:"uuid"`
}

type WSWriteReq struct {
	Handle string `json:"handle"`
	UUID   string `json:"uuid"`
	Data   string `json:"data"` // base64
}

type WSNotifyStartReq struct {
	Handle   string `json:"handle"`
	UUID     string `json:"uuid"`
	Duration int    `json:"duration"`
}

type WSNotifyStopReq struct {
	Handle string `json:"handle"`
	UUID   string `json:"uuid"`
}

// --- Response payloads ---

type WSScanDevice struct {
	Address string `json:"address"`
	Name    string `json:"name"`
	RSSI    int    `json:"rssi"`
}

type WSScanResult struct {
	Devices []WSScanDevice `json:"devices"`
}

type WSConnectedResult struct {
	Handle string `json:"handle"`
	MTU    int    `json:"mtu"`
}

type WSServicesResult struct {
	Services []WSService `json:"services"`
}

type WSService struct {
	UUID            string             `json:"uuid"`
	Characteristics []WSCharacteristic `json:"characteristics"`
}

type WSCharacteristic struct {
	UUID       string   `json:"uuid"`
	Properties []string `json:"properties"`
}

type WSReadResultData struct {
	Data string `json:"data"` // base64
}

type WSNotificationData struct {
	Handle string `json:"handle"`
	UUID   string `json:"uuid"`
	Data   string `json:"data"` // base64
}

type WSAudioPlayReq struct {
	Path string `json:"path"`
	Loop bool   `json:"loop"`
}

type WSAudioStatusResult struct {
	Playing bool `json:"playing"`
}

type WSErrorData struct {
	Error string `json:"error"`
}
