package station

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"io"
	"strings"
	"sync"
	"time"

	"github.com/fxamacker/cbor/v2"
)

const SMPCharUUID = "da2e7828-fbce-4e01-ae9e-261174997c48"

const (
	smpOpRead  = 0
	smpOpWrite = 2

	smpGrpOS  = 0
	smpGrpImg = 1

	smpCmdOSReset   = 5
	smpCmdImgState  = 0
	smpCmdImgUpload = 1
	smpCmdImgErase  = 5
)

type SlotInfo struct {
	Slot      int    `json:"slot"`
	Hash      []byte `json:"hash"`
	Version   string `json:"version"`
	Bootable  bool   `json:"bootable"`
	Pending   bool   `json:"pending"`
	Confirmed bool   `json:"confirmed"`
	Active    bool   `json:"active"`
}

func (s SlotInfo) HashHex() string {
	if len(s.Hash) >= 8 {
		return fmt.Sprintf("%x", s.Hash[:8])
	}
	return fmt.Sprintf("%x", s.Hash)
}

type UploadResult struct {
	Success   bool    `json:"success"`
	BytesSent int     `json:"bytes_sent"`
	ElapsedS  float64 `json:"elapsed_secs"`
	SpeedKBps float64 `json:"speed_kbps"`
	Error     string  `json:"error,omitempty"`
}

type OTAResult struct {
	Success  bool          `json:"success"`
	BaseHash string        `json:"base_hash"`
	NewHash  string        `json:"new_hash,omitempty"`
	Upload   *UploadResult `json:"upload,omitempty"`
	Error    string        `json:"error,omitempty"`
}

// SMPClient communicates with an MCUboot-based device over BLE using SMP.
type SMPClient struct {
	conn     BLEConnection
	response []byte
	mu       sync.Mutex
	ch       chan []byte
}

func NewSMPClient(conn BLEConnection) *SMPClient {
	return &SMPClient{
		conn: conn,
		ch:   make(chan []byte, 1),
	}
}

func smpHeader(op, group, cmdID int, payload []byte, seq int) []byte {
	hdr := make([]byte, 8)
	hdr[0] = byte(op)
	hdr[1] = 0 // flags
	binary.BigEndian.PutUint16(hdr[2:4], uint16(len(payload)))
	binary.BigEndian.PutUint16(hdr[4:6], uint16(group))
	hdr[6] = byte(seq)
	hdr[7] = byte(cmdID)
	return append(hdr, payload...)
}

func (c *SMPClient) notificationHandler(data []byte) {
	select {
	case c.ch <- data:
	default:
	}
}

func (c *SMPClient) Start() error {
	return c.conn.EnableNotifications(SMPCharUUID, c.notificationHandler)
}

func (c *SMPClient) sendRecv(op, group, cmdID int, payload map[string]interface{}, timeout time.Duration) (map[string]interface{}, error) {
	encoded, err := cbor.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("cbor encode: %w", err)
	}

	pkt := smpHeader(op, group, cmdID, encoded, 0)

	// Drain any pending notification
	select {
	case <-c.ch:
	default:
	}

	if err := c.conn.WriteCharacteristic(SMPCharUUID, pkt); err != nil {
		return nil, fmt.Errorf("write SMP: %w", err)
	}

	select {
	case resp := <-c.ch:
		if len(resp) < 8 {
			return nil, fmt.Errorf("SMP response too short: %d bytes", len(resp))
		}
		var result map[string]interface{}
		if err := cbor.Unmarshal(resp[8:], &result); err != nil {
			return nil, fmt.Errorf("cbor decode response: %w", err)
		}
		return result, nil
	case <-time.After(timeout):
		return nil, fmt.Errorf("SMP response timeout after %v", timeout)
	}
}

// ImageList reads the MCUboot image state (slot 0 and slot 1).
func (c *SMPClient) ImageList() ([]SlotInfo, error) {
	resp, err := c.sendRecv(smpOpRead, smpGrpImg, smpCmdImgState, map[string]interface{}{}, 15*time.Second)
	if err != nil {
		return nil, err
	}

	images, ok := resp["images"]
	if !ok {
		return nil, nil
	}

	imgList, ok := images.([]interface{})
	if !ok {
		return nil, fmt.Errorf("unexpected images type: %T", images)
	}

	var slots []SlotInfo
	for _, item := range imgList {
		img, ok := item.(map[interface{}]interface{})
		if !ok {
			continue
		}

		slot := SlotInfo{}
		if v, ok := img["slot"]; ok {
			slot.Slot = toInt(v)
		}
		if v, ok := img["hash"]; ok {
			if b, ok := v.([]byte); ok {
				slot.Hash = b
			}
		}
		if v, ok := img["version"]; ok {
			slot.Version = fmt.Sprintf("%v", v)
		}
		if v, ok := img["bootable"]; ok {
			slot.Bootable = toBool(v)
		}
		if v, ok := img["pending"]; ok {
			slot.Pending = toBool(v)
		}
		if v, ok := img["confirmed"]; ok {
			slot.Confirmed = toBool(v)
		}
		if v, ok := img["active"]; ok {
			slot.Active = toBool(v)
		}
		slots = append(slots, slot)
	}
	return slots, nil
}

// ImageUpload uploads a DFU zip to the device's slot 1.
func (c *SMPClient) ImageUpload(dfuPath string, chunkSize int, progressCb func(sent, total int)) (*UploadResult, error) {
	if chunkSize == 0 {
		chunkSize = 400
	}

	imgData, err := extractBinFromZip(dfuPath)
	if err != nil {
		return &UploadResult{Error: err.Error()}, nil
	}

	shaSum := sha256.Sum256(imgData)
	total := len(imgData)
	off := 0
	start := time.Now()

	for off < total {
		end := off + chunkSize
		if end > total {
			end = total
		}
		chunk := imgData[off:end]

		payload := map[string]interface{}{
			"off":  off,
			"data": chunk,
		}
		if off == 0 {
			payload["len"] = total
			payload["sha"] = shaSum[:]
			payload["image"] = 0
		}

		resp, err := c.sendRecv(smpOpWrite, smpGrpImg, smpCmdImgUpload, payload, 30*time.Second)
		if err != nil {
			elapsed := time.Since(start).Seconds()
			return &UploadResult{BytesSent: off, ElapsedS: elapsed, Error: err.Error()}, nil
		}

		if rc := getRC(resp); rc != 0 {
			elapsed := time.Since(start).Seconds()
			return &UploadResult{
				BytesSent: off, ElapsedS: elapsed,
				Error: fmt.Sprintf("SMP rc=%d at offset %d/%d", rc, off, total),
			}, nil
		}

		if nextOff, ok := resp["off"]; ok {
			off = toInt(nextOff)
		} else {
			off += len(chunk)
		}

		if progressCb != nil {
			progressCb(off, total)
		}
	}

	elapsed := time.Since(start).Seconds()
	speed := float64(total) / elapsed / 1024
	return &UploadResult{
		Success:   true,
		BytesSent: total,
		ElapsedS:  elapsed,
		SpeedKBps: speed,
	}, nil
}

// ImageTest marks a slot 1 image as pending (test).
func (c *SMPClient) ImageTest(imgHash []byte) (map[string]interface{}, error) {
	return c.sendRecv(smpOpWrite, smpGrpImg, smpCmdImgState, map[string]interface{}{
		"hash":    imgHash,
		"confirm": false,
	}, 15*time.Second)
}

// ImageConfirm confirms a running image.
func (c *SMPClient) ImageConfirm(imgHash []byte) (map[string]interface{}, error) {
	return c.sendRecv(smpOpWrite, smpGrpImg, smpCmdImgState, map[string]interface{}{
		"hash":    imgHash,
		"confirm": true,
	}, 15*time.Second)
}

// ImageErase erases slot 1.
func (c *SMPClient) ImageErase() (map[string]interface{}, error) {
	return c.sendRecv(smpOpWrite, smpGrpImg, smpCmdImgErase, map[string]interface{}{}, 30*time.Second)
}

// Reset sends an OS reset command to the device.
func (c *SMPClient) Reset() error {
	encoded, err := cbor.Marshal(map[string]interface{}{})
	if err != nil {
		return err
	}
	pkt := smpHeader(smpOpWrite, smpGrpOS, smpCmdOSReset, encoded, 0)
	return c.conn.WriteCharacteristic(SMPCharUUID, pkt)
}

func extractBinFromZip(path string) ([]byte, error) {
	r, err := zip.OpenReader(path)
	if err != nil {
		return nil, fmt.Errorf("open DFU zip: %w", err)
	}
	defer r.Close()

	for _, f := range r.File {
		if strings.HasSuffix(f.Name, ".bin") {
			rc, err := f.Open()
			if err != nil {
				return nil, fmt.Errorf("open %s in zip: %w", f.Name, err)
			}
			defer rc.Close()
			var buf bytes.Buffer
			if _, err := io.Copy(&buf, rc); err != nil {
				return nil, fmt.Errorf("read %s: %w", f.Name, err)
			}
			return buf.Bytes(), nil
		}
	}
	return nil, fmt.Errorf("no .bin file found in DFU zip")
}

// OTAFullCycle runs a complete OTA cycle: check → upload → test → reset → verify.
func OTAFullCycle(ble BLEHost, dfuPath string, deviceName string, rebootWait time.Duration) (*OTAResult, error) {
	if rebootWait == 0 {
		rebootWait = 30 * time.Second
	}

	conn, err := ble.Scan(nil, 30)
	if err != nil {
		return nil, fmt.Errorf("scan: %w", err)
	}

	var addr string
	for _, d := range conn {
		if d.Name == deviceName {
			addr = d.Address
			break
		}
	}
	if addr == "" {
		return &OTAResult{Error: fmt.Sprintf("device %q not found", deviceName)}, nil
	}

	bleConn, err := ble.Connect(nil, addr)
	if err != nil {
		return &OTAResult{Error: fmt.Sprintf("connect: %v", err)}, nil
	}
	defer bleConn.Disconnect()

	smp := NewSMPClient(bleConn)
	if err := smp.Start(); err != nil {
		return &OTAResult{Error: fmt.Sprintf("start SMP notifications: %v", err)}, nil
	}

	slots, err := smp.ImageList()
	if err != nil {
		return &OTAResult{Error: fmt.Sprintf("image list: %v", err)}, nil
	}

	var baseHash string
	for _, s := range slots {
		if s.Slot == 0 {
			baseHash = s.HashHex()
			break
		}
	}
	if baseHash == "" {
		return &OTAResult{Error: "no slot 0 image"}, nil
	}

	upload, err := smp.ImageUpload(dfuPath, 400, nil)
	if err != nil {
		return &OTAResult{BaseHash: baseHash, Upload: upload, Error: err.Error()}, nil
	}
	if !upload.Success {
		return &OTAResult{BaseHash: baseHash, Upload: upload, Error: upload.Error}, nil
	}

	slots, err = smp.ImageList()
	if err != nil {
		return &OTAResult{BaseHash: baseHash, Upload: upload, Error: fmt.Sprintf("post-upload image list: %v", err)}, nil
	}

	var slot1Hash []byte
	for _, s := range slots {
		if s.Slot == 1 {
			slot1Hash = s.Hash
			break
		}
	}
	if slot1Hash == nil {
		return &OTAResult{BaseHash: baseHash, Upload: upload, Error: "slot 1 empty after upload"}, nil
	}

	if _, err := smp.ImageTest(slot1Hash); err != nil {
		return &OTAResult{BaseHash: baseHash, Upload: upload, Error: fmt.Sprintf("image test: %v", err)}, nil
	}

	if err := smp.Reset(); err != nil {
		return &OTAResult{BaseHash: baseHash, Upload: upload, Error: fmt.Sprintf("reset: %v", err)}, nil
	}

	bleConn.Disconnect()
	time.Sleep(rebootWait)

	// Reconnect and verify
	devs, err := ble.Scan(nil, 45)
	if err != nil {
		return &OTAResult{BaseHash: baseHash, Upload: upload, Error: fmt.Sprintf("post-reset scan: %v", err)}, nil
	}

	addr = ""
	for _, d := range devs {
		if d.Name == deviceName {
			addr = d.Address
			break
		}
	}
	if addr == "" {
		return &OTAResult{BaseHash: baseHash, Upload: upload, Error: "device not found after reset"}, nil
	}

	bleConn2, err := ble.Connect(nil, addr)
	if err != nil {
		return &OTAResult{BaseHash: baseHash, Upload: upload, Error: fmt.Sprintf("post-reset connect: %v", err)}, nil
	}
	defer bleConn2.Disconnect()

	smp2 := NewSMPClient(bleConn2)
	if err := smp2.Start(); err != nil {
		return &OTAResult{BaseHash: baseHash, Upload: upload, Error: fmt.Sprintf("post-reset SMP: %v", err)}, nil
	}

	slots, err = smp2.ImageList()
	if err != nil {
		return &OTAResult{BaseHash: baseHash, Upload: upload, Error: fmt.Sprintf("post-reset image list: %v", err)}, nil
	}

	var newHash string
	for _, s := range slots {
		if s.Slot == 0 {
			newHash = s.HashHex()
			break
		}
	}

	success := newHash != "" && newHash != baseHash
	result := &OTAResult{
		Success:  success,
		BaseHash: baseHash,
		NewHash:  newHash,
		Upload:   upload,
	}
	if !success {
		result.Error = fmt.Sprintf("hash unchanged: %s", baseHash)
	}
	return result, nil
}

func getRC(resp map[string]interface{}) int {
	if v, ok := resp["rc"]; ok {
		return toInt(v)
	}
	return 0
}

func toInt(v interface{}) int {
	switch n := v.(type) {
	case int:
		return n
	case int64:
		return int(n)
	case uint64:
		return int(n)
	case float64:
		return int(n)
	default:
		return 0
	}
}

func toBool(v interface{}) bool {
	switch b := v.(type) {
	case bool:
		return b
	default:
		return false
	}
}

// ReadDFUBin extracts the .bin image from a DFU zip without uploading.
func ReadDFUBin(dfuPath string) ([]byte, error) {
	return extractBinFromZip(dfuPath)
}

// DFUImageHash returns the SHA-256 hash of the .bin in a DFU zip.
func DFUImageHash(dfuPath string) ([]byte, error) {
	data, err := extractBinFromZip(dfuPath)
	if err != nil {
		return nil, err
	}
	h := sha256.Sum256(data)
	return h[:], nil
}

