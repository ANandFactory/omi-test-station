package esp32

import (
	"context"
	"fmt"
	"time"

	"go.bug.st/serial"
)

type USBCDCTransport struct {
	port    string
	baud    int
	ser     serial.Port
	opened  bool
	timeout int
}

func NewUSBCDCTransport(port string, baud int) *USBCDCTransport {
	return &USBCDCTransport{
		port:    port,
		baud:    baud,
		timeout: 2000,
	}
}

func (u *USBCDCTransport) Name() string { return "usb-cdc" }

func (u *USBCDCTransport) Open(ctx context.Context) error {
	mode := &serial.Mode{BaudRate: u.baud}
	ser, err := serial.Open(u.port, mode)
	if err != nil {
		return fmt.Errorf("open %s: %w", u.port, err)
	}
	ser.SetDTR(false)
	ser.SetRTS(false)
	ser.SetReadTimeout(time.Duration(u.timeout) * time.Millisecond)
	u.ser = ser
	u.opened = true

	time.Sleep(500 * time.Millisecond)
	buf := make([]byte, 4096)
	ser.Read(buf)

	return nil
}

func (u *USBCDCTransport) Close() error {
	if u.ser != nil {
		u.ser.Close()
		u.ser = nil
	}
	u.opened = false
	return nil
}

func (u *USBCDCTransport) IsOpen() bool { return u.opened }
func (u *USBCDCTransport) Port() string { return u.port }

func (u *USBCDCTransport) Send(cmd string) error {
	if u.ser == nil {
		return fmt.Errorf("UART not open")
	}
	_, err := u.ser.Write([]byte(cmd + "\r\n"))
	return err
}

func (u *USBCDCTransport) ReadLine() (string, error) {
	if u.ser == nil {
		return "", fmt.Errorf("UART not open")
	}
	buf := make([]byte, 4096)
	n, err := u.ser.Read(buf)
	if err != nil {
		return "", err
	}
	return string(buf[:n]), nil
}

func (u *USBCDCTransport) Flush() error {
	if u.ser == nil {
		return nil
	}
	buf := make([]byte, 4096)
	u.ser.Read(buf)
	return nil
}

func (u *USBCDCTransport) SetTimeout(ms int) {
	u.timeout = ms
	if u.ser != nil {
		u.ser.SetReadTimeout(time.Duration(ms) * time.Millisecond)
	}
}
