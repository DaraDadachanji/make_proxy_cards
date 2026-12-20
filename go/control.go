package main

// The browser's control socket. From WSL, a Windows browser's socket is out of reach (it only listens to
// Windows itself), so PowerShell relays the messages over its input and output.

import (
	"bufio"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"regexp"
	"strings"
	"time"
	"unicode/utf16"

	"golang.org/x/net/websocket"
)

// control sends one command and reads its response.
type control interface {
	call(request []byte, response any) error
	close()
}

type socketControl struct{ socket *websocket.Conn }

func (c socketControl) call(request []byte, response any) error {
	c.socket.SetDeadline(time.Now().Add(10 * time.Second))
	if _, err := c.socket.Write(request); err != nil {
		return err
	}
	return websocket.JSON.Receive(c.socket, response)
}

func (c socketControl) close() { c.socket.Close() }

const relayScript = `$ErrorActionPreference = 'Stop'
$ProgressPreference = 'SilentlyContinue'
$none = [Threading.CancellationToken]::None
$ws = New-Object System.Net.WebSockets.ClientWebSocket
$ws.ConnectAsync([Uri]'%s', $none).Wait()
$buffer = New-Object byte[] 65536
while ($null -ne ($line = [Console]::In.ReadLine())) {
  $bytes = [Text.Encoding]::UTF8.GetBytes($line)
  $ws.SendAsync((New-Object System.ArraySegment[byte] -ArgumentList @(,$bytes)), 'Text', $true, $none).Wait()
  $message = New-Object IO.MemoryStream
  do {
    $part = $ws.ReceiveAsync((New-Object System.ArraySegment[byte] -ArgumentList @(,$buffer)), $none).Result
    $message.Write($buffer, 0, $part.Count)
  } until ($part.EndOfMessage)
  [Console]::Out.WriteLine([Convert]::ToBase64String($message.ToArray()))
}`

type relayControl struct {
	command *exec.Cmd
	input   io.WriteCloser
	lines   chan string
}

func (c relayControl) call(request []byte, response any) error {
	if _, err := c.input.Write(append(request, '\n')); err != nil {
		return err
	}
	select {
	case line, ok := <-c.lines:
		if !ok {
			return errors.New("the connection to the browser ended")
		}
		data, err := base64.StdEncoding.DecodeString(strings.TrimSpace(line))
		if err != nil {
			return err
		}
		return json.Unmarshal(data, response)
	case <-time.After(30 * time.Second): // PowerShell is slow to start
		return errors.New("the browser did not answer")
	}
}

func (c relayControl) close() {
	c.input.Close()
	c.command.Process.Kill()
	c.command.Wait()
}

var socketPath = regexp.MustCompile(`^/devtools/browser/[A-Za-z0-9-]+$`)
var digits = regexp.MustCompile(`^[0-9]+$`)

// dialBrowser connects to the control socket the browser reported.
func dialBrowser(port, path string, relay bool) (control, error) {
	// both end up in a script, so check they are what they should be
	if !digits.MatchString(port) || !socketPath.MatchString(path) {
		return nil, fmt.Errorf("unexpected control address %q %q", port, path)
	}
	address := "ws://127.0.0.1:" + port + path
	if !relay {
		socket, err := websocket.Dial(address, "", "http://localhost")
		if err != nil {
			return nil, err
		}
		return socketControl{socket}, nil
	}
	var encoded []byte
	for _, unit := range utf16.Encode([]rune(fmt.Sprintf(relayScript, address))) {
		encoded = binary.LittleEndian.AppendUint16(encoded, unit)
	}
	command := exec.Command(windowsTool("powershell.exe", "WindowsPowerShell/v1.0"), "-NoProfile", "-NonInteractive",
		"-EncodedCommand", base64.StdEncoding.EncodeToString(encoded))
	input, err := command.StdinPipe()
	if err != nil {
		return nil, err
	}
	out, err := command.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := command.Start(); err != nil {
		return nil, err
	}
	lines := make(chan string, 1)
	go func() {
		defer close(lines)
		reader := bufio.NewReader(out)
		for {
			line, err := reader.ReadString('\n')
			if err != nil {
				return
			}
			lines <- line
		}
	}()
	return relayControl{command, input, lines}, nil
}
