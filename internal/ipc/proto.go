// Package ipc defines the local Unix socket protocol used between the daemon
// and the command line interface.
package ipc

import "encoding/json"

// APIVersion changes only when the IPC contract makes a breaking change.
const APIVersion = 2

// Supported IPC command constants.
const (
	CmdDevices              = "devices"
	CmdPair                 = "pair"
	CmdPairListen           = "pair_listen"
	CmdUnpair               = "unpair"
	CmdPing                 = "ping"
	CmdBattery              = "battery"
	CmdConnectivity         = "connectivity"
	CmdClipboardPush        = "clipboard_push"
	CmdRunList              = "run_list"
	CmdRunExec              = "run_exec"
	CmdShare                = "share"
	CmdConnect              = "connect"
	CmdBluetoothStatus      = "bluetooth_status"
	CmdBroadcastStart       = "broadcast_start"
	CmdBroadcastStop        = "broadcast_stop"
	CmdWatch                = "watch"
	CmdSftpMount            = "sftp_mount"
	CmdSftpInfo             = "sftp_info"
	CmdSftpVolumes          = "sftp_volumes"
	CmdNotifyReply          = "notify_reply"
	CmdNotifyDismiss        = "notify_dismiss"
	CmdNotifyAction         = "notify_action"
	CmdCallMute             = "call_mute"
	CmdFindMyPhone          = "findmyphone"
	CmdLock                 = "lock"
	CmdUnlock               = "unlock"
	CmdSendSMS              = "send_sms"
	CmdSmsRequestConvs      = "sms_request_conversations"
	CmdSmsRequestConv       = "sms_request_conversation"
	CmdSmsRequestAttachment = "sms_request_attachment"
	CmdContactsSync         = "contacts_sync"
	CmdContactsList         = "contacts_list"
	CmdContactsClear        = "contacts_clear"
	CmdSftpMountLocal       = "sftp_mount_local"
	CmdSftpUnmount          = "sftp_unmount"
	CmdStatus               = "status"
	CmdMprisStatus          = "mpris_status"
	CmdMprisAction          = "mpris_action"
	CmdMprisRemote          = "mpris_remote"
	CmdSftpBrowse           = "sftp_browse"
	CmdRemoteVolumeList     = "remote_volume_list"
	CmdRemoteVolumeSet      = "remote_volume_set"
	CmdRemoteVolumeMute     = "remote_volume_mute"
	CmdHello                = "hello"
	CmdConfigGet            = "config_get"
	CmdConfigSchema         = "config_schema"
)

// ConnectPayload carries the target address for the CmdConnect command.
// Exactly one of IP or Bluetooth must be set.
type ConnectPayload struct {
	IP        string `json:"ip,omitempty"`
	Bluetooth string `json:"bluetooth,omitempty"`
}

// ConnectResult identifies the device that completed a synchronous connect.
// It is empty for the asynchronous IP path.
type ConnectResult struct {
	DeviceID string `json:"deviceId,omitempty"`
}

// BluetoothStatusDevice is one OS-bonded Bluetooth device. Paired is the OS
// bond; it is separate from KDE Connect pairing.
type BluetoothStatusDevice struct {
	Address   string `json:"address"`
	Name      string `json:"name,omitempty"`
	Paired    bool   `json:"paired"`
	Connected bool   `json:"connected"`
	// LinkOwned is optional and additive: when present (true) the daemon
	// opened the ACL link (or successfully dialled over it) rather than
	// inheriting a link opened by another client. Omitted when false, which
	// is the case on backends that do not track link ownership.
	LinkOwned bool `json:"linkOwned,omitempty"`
}

// BluetoothStatusResponse is the daemon-owned Bluetooth transport snapshot.
// Note explains a disabled or unavailable transport without turning an
// expected state into an IPC failure.
type BluetoothStatusResponse struct {
	Enabled   bool                    `json:"enabled"`
	Available bool                    `json:"available"`
	Backend   string                  `json:"backend,omitempty"`
	PowerOn   bool                    `json:"powerOn"`
	Devices   []BluetoothStatusDevice `json:"devices"`
	Note      string                  `json:"note,omitempty"`
	Error     string                  `json:"error,omitempty"`
	// LastDialError is optional and additive: a class label for the most
	// recent failed Bluetooth dial (for example "timeout" or "not_paired"),
	// never raw error text. Omitted when no dial has failed since the last
	// successful one.
	LastDialError string `json:"lastDialError,omitempty"`
}

// ClipboardPushResponse is the data of a clipboard_push reply on success:
// Kind is "text" for a text push, "image" when an image was sent (File is
// its base name), and "none" when the clipboard was empty and nothing was
// sent. DeviceID and DeviceName are optional additive fields populated by
// current daemons so clients (KCDBar/CLI) can name the recipient without a
// second devices lookup; older daemons may omit them, and text pushes on
// older daemons omit data entirely.
type ClipboardPushResponse struct {
	Kind       string `json:"kind"`
	File       string `json:"file,omitempty"`
	DeviceID   string `json:"deviceId,omitempty"`
	DeviceName string `json:"deviceName,omitempty"`
}

// Request is sent from the client to the local daemon.
type Request struct {
	Command string          `json:"cmd"`
	ID      json.RawMessage `json:"id,omitempty"`
	Payload json.RawMessage `json:"payload,omitempty"`
}

// HelloPayload identifies a client asking for capability discovery.
type HelloPayload struct {
	Client        string `json:"client,omitempty"`
	ClientVersion string `json:"clientVersion,omitempty"`
	APIVersions   []int  `json:"apiVersions,omitempty"`
	KeepAlive     bool   `json:"keepAlive,omitempty"`
}

// HelloResponse describes the additive IPC surface supported by the daemon.
type HelloResponse struct {
	APIVersion    int             `json:"apiVersion"`
	DaemonVersion string          `json:"daemonVersion"`
	Commands      []string        `json:"commands"`
	Events        []string        `json:"events"`
	OptInEvents   []string        `json:"optInEvents"`
	Plugins       map[string]bool `json:"plugins"`
	Features      []string        `json:"features"`
}

// ConfigGetPayload selects effective configuration keys; empty means all
// supported API-visible settings.
type ConfigGetPayload struct {
	Keys []string `json:"keys,omitempty"`
}

// WatchPayload is used for CmdWatch to configure event streaming.
type WatchPayload struct {
	Events  []string `json:"events,omitempty"`
	Handles []string `json:"handles,omitempty"`
	Since   uint64   `json:"since,omitempty"`
}

// Response is sent from the daemon back to the client.
type Response struct {
	ID      json.RawMessage `json:"id,omitempty"`
	OK      bool            `json:"ok"`
	Error   string          `json:"error,omitempty"`
	Code    string          `json:"code,omitempty"`
	Details json.RawMessage `json:"details,omitempty"`
	Data    json.RawMessage `json:"data,omitempty"`
}

const (
	CodeInvalidPayload       = "invalid_payload"
	CodeUnknownCommand       = "unknown_command"
	CodeDeviceNotFound       = "device_not_found"
	CodePluginDisabled       = "plugin_disabled"
	CodePluginDisabledDevice = "plugin_disabled_for_device"
	CodeTimeout              = "timeout"
	CodeNotSupported         = "not_supported"
	CodePermissionDenied     = "permission_denied"
	CodeInternal             = "internal"
)

// Err creates a stable, machine-readable IPC error response.
func Err(code, message string, details any) Response {
	response := Response{OK: false, Code: code, Error: message}
	if details != nil {
		response.Details, _ = json.Marshal(details)
	}
	return response
}

// PairListenResult is returned by CmdPairListen on success.
type PairListenResult struct {
	DeviceID        string `json:"deviceId"`
	DeviceName      string `json:"deviceName"`
	VerificationKey string `json:"verificationKey,omitempty"`
	// Fingerprint is the SHA256 hex of the candidate's live TLS
	// certificate, so callers can pin the expected peer.
	Fingerprint string `json:"fingerprint,omitempty"`
}

// PairResult is returned by CmdPair. VerificationKey is the peer-displayed
// code; empty when nothing was requested (paired, or accepted peer request).
type PairResult struct {
	VerificationKey string `json:"verificationKey,omitempty"`
}

// DevicePayload is sent in requests requiring a device ID (like pair/unpair/ping).
type DevicePayload struct {
	DeviceID string `json:"deviceId"`
	Key      string `json:"key,omitempty"`
}

// PairPayload is used for CmdPair.
type PairPayload struct {
	DeviceID string `json:"deviceId"`
	// Reject declines a pending request or unpairs. Without it, pair accepts.
	Reject bool `json:"reject,omitempty"`
}

// SharePayload is used for CmdShare.
type SharePayload struct {
	DeviceID string `json:"deviceId"`
	FilePath string `json:"filePath"`
}

// NotifyReplyPayload is used for CmdNotifyReply.
type NotifyReplyPayload struct {
	DeviceID string `json:"deviceId"`
	ReplyID  string `json:"replyId"`
	Message  string `json:"message"`
}

// NotifyDismissPayload is used for CmdNotifyDismiss.
type NotifyDismissPayload struct {
	DeviceID       string `json:"deviceId"`
	NotificationID string `json:"notificationId"`
}

// NotifyActionPayload is used for CmdNotifyAction.
type NotifyActionPayload struct {
	DeviceID       string `json:"deviceId"`
	NotificationID string `json:"notificationId,omitempty"`
	Key            string `json:"key,omitempty"`
	Action         string `json:"action"`
}

// SMSPayload is used for CmdSendSMS.
type SMSPayload struct {
	DeviceID    string `json:"deviceId"`
	PhoneNumber string `json:"phoneNumber"`
	Message     string `json:"message"`
	SubID       *int64 `json:"subID,omitempty"`
}

// SMSConvPayload is used for CmdSmsRequestConv.
type SMSConvPayload struct {
	DeviceID string `json:"deviceId"`
	ThreadID int64  `json:"threadID"`
	// Pointers keep an omitted field out of the packet: the phone reads an
	// explicit 0 as "older than the epoch" or "zero messages" and returns nothing.
	RangeStartTimestamp *int64 `json:"rangeStartTimestamp,omitempty"`
	NumberToRequest     *int64 `json:"numberToRequest,omitempty"`
}

// SMSAttachmentPayload is used for CmdSmsRequestAttachment.
type SMSAttachmentPayload struct {
	DeviceID         string `json:"deviceId"`
	PartID           int64  `json:"partID"`
	UniqueIdentifier string `json:"uniqueIdentifier"`
	ThreadID         *int64 `json:"threadID,omitempty"`
}

// StatusBattery is a cached device battery reading in CmdStatus output.
type StatusBattery struct {
	Charge   int   `json:"charge"`
	Charging bool  `json:"charging"`
	AgeMs    int64 `json:"ageMs"`
}

// StatusDevice describes one known device in CmdStatus output.
type StatusDevice struct {
	ID               string         `json:"id"`
	Name             string         `json:"name"`
	Type             string         `json:"type"`
	State            string         `json:"state"`
	Connected        bool           `json:"connected"`
	Transport        string         `json:"transport,omitempty"`
	BluetoothAddress string         `json:"bluetoothAddress,omitempty"`
	Addr             string         `json:"addr,omitempty"`
	Battery          *StatusBattery `json:"battery,omitempty"`
	LastSeen         string         `json:"lastSeen,omitempty"`
}

// StatusResponse is returned by CmdStatus.
type StatusResponse struct {
	Version        string         `json:"version"`
	StartedAt      string         `json:"startedAt"`
	UptimeHuman    string         `json:"uptimeHuman"`
	SocketPath     string         `json:"socketPath"`
	ConfigPath     string         `json:"configPath"`
	TCPPort        int            `json:"tcpPort,omitempty"`
	Plugins        []string       `json:"plugins"`
	DeviceCount    int            `json:"deviceCount"`
	ConnectedCount int            `json:"connectedCount"`
	Devices        []StatusDevice `json:"devices,omitempty"`
}

// SftpInfoPayload is used for CmdSftpInfo. ShowPassword is opt-in because
// the response carries a live credential; without it the password is omitted.
type SftpInfoPayload struct {
	DeviceID     string `json:"deviceId"`
	ShowPassword bool   `json:"showPassword,omitempty"`
}

// SftpInfoResponse carries cached SFTP details from CmdSftpInfo; Password is
// omitted unless the request set ShowPassword.
type SftpInfoResponse struct {
	IP       string                  `json:"ip"`
	Port     json.Number             `json:"port"`
	User     string                  `json:"user"`
	Password string                  `json:"password,omitempty"`
	Path     string                  `json:"path"`
	Volumes  []StorageVolumeResponse `json:"volumes,omitempty"`
	Mounted  bool                    `json:"mounted"`
	// MountPoint is the local directory the device's storage is mounted at.
	MountPoint string `json:"mountPoint,omitempty"`
}

// StorageVolumeResponse describes a single browsable storage root on a device.
type StorageVolumeResponse struct {
	Name string `json:"name"`
	Path string `json:"path"`
}

// SftpMountPayload is used for CmdSftpMount and CmdSftpMountLocal. ReadOnly
// is a pointer so absent falls back to config instead of forcing writable.
type SftpMountPayload struct {
	DeviceID string `json:"deviceId"`
	ReadOnly *bool  `json:"readOnly,omitempty"`
}

// SftpBrowsePayload is used for CmdSftpBrowse.
type SftpBrowsePayload struct {
	DeviceID string `json:"deviceId"`
	Volume   string `json:"volume,omitempty"`
	ReadOnly *bool  `json:"readOnly,omitempty"`
}

// SftpBrowseResponse is returned by CmdSftpBrowse.
type SftpBrowseResponse struct {
	Path    string                  `json:"path,omitempty"`
	Volumes []StorageVolumeResponse `json:"volumes,omitempty"`
}

type MprisPlayerInfo struct {
	DisplayName    string `json:"displayName"`
	BusName        string `json:"busName"`
	ShortName      string `json:"shortName"`
	Title          string `json:"title"`
	Artist         string `json:"artist"`
	Album          string `json:"album"`
	PlaybackStatus string `json:"playbackStatus"`
	IsPlaying      bool   `json:"isPlaying"`
	Volume         int    `json:"volume"`
	Pos            int64  `json:"pos"`
	PosAnchorMs    int64  `json:"posAnchorMs,omitempty"`
	Length         int64  `json:"length"`
	AlbumArtUrl    string `json:"albumArtUrl"`
	CanSeek        bool   `json:"canSeek"`
	CanGoNext      bool   `json:"canGoNext"`
	CanGoPrevious  bool   `json:"canGoPrevious"`
	CanPlay        bool   `json:"canPlay"`
	CanPause       bool   `json:"canPause"`
	Error          string `json:"error,omitempty"`
}

type MprisStatusResponse struct {
	WatcherRunning bool              `json:"watcherRunning"`
	DeviceCount    int               `json:"deviceCount"`
	Players        []MprisPlayerInfo `json:"players"`
	PlayerMappings map[string]string `json:"playerMappings"`
}

type MprisActionPayload struct {
	DeviceID string `json:"deviceId"`
	Player   string `json:"player,omitempty"`
	Action   string `json:"action,omitempty"`
	Volume   *int   `json:"volume,omitempty"`
	// Seek: relative ms. SetPosition: absolute ms; wins over Seek.
	Seek        *int64 `json:"seek,omitempty"`
	SetPosition *int64 `json:"setPosition,omitempty"`
}

type MprisRemotePlayer struct {
	DeviceID       string `json:"deviceId"`
	Player         string `json:"player"`
	Title          string `json:"title"`
	Artist         string `json:"artist"`
	Album          string `json:"album"`
	AlbumArtUrl    string `json:"albumArtUrl"`
	Url            string `json:"url,omitempty"`
	Length         int64  `json:"length"`
	Pos            int64  `json:"pos"`
	IsPlaying      bool   `json:"isPlaying"`
	Volume         int    `json:"volume"`
	PlaybackStatus string `json:"playbackStatus"`
	CanSeek        bool   `json:"canSeek"`
	CanGoNext      bool   `json:"canGoNext"`
	CanGoPrevious  bool   `json:"canGoPrevious"`
	CanPlay        bool   `json:"canPlay"`
	CanPause       bool   `json:"canPause"`
	CanControl     bool   `json:"canControl"`
	// Stale marks a retained last-known state during a short reconnect.
	Stale bool `json:"stale,omitempty"`
}

type MprisRemoteResponse struct {
	Players []MprisRemotePlayer `json:"players"`
}

// ContactSummary is the parsed, display-safe view of one contact.
type ContactSummary struct {
	UID       string   `json:"uid"`
	Name      string   `json:"name"`
	Phones    []string `json:"phones,omitempty"`
	Emails    []string `json:"emails,omitempty"`
	Timestamp int64    `json:"timestamp"`
}
