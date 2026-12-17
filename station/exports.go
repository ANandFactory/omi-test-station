package station

import (
	nrfsdk "anf-station-sdk/nrf"
	sdk "anf-station-sdk/station"
)

// Type aliases — re-export SDK types so external packages can use station.X
type Attachment = sdk.Attachment
type AudioOutput = sdk.AudioOutput
type AudioPlayback = sdk.AudioPlayback
type AudioPlayer = sdk.AudioPlayer
type BLEConnection = sdk.BLEConnection
type BLEHost = sdk.BLEHost
type CachedDevice = sdk.CachedDevice
type Capabilities = sdk.Capabilities
type Capability = sdk.Capability
type DeviceIdentity = sdk.DeviceIdentity
type FlashOpts = sdk.FlashOpts
type HardwareIDs = sdk.HardwareIDs
type MachineInfo = sdk.MachineInfo
type PhaseCtx = sdk.PhaseCtx
type Phase = sdk.Phase
type PhaseInfo = sdk.PhaseInfo
type PowerProfiler = sdk.PowerProfiler
type PowerSamples = sdk.PowerSamples
type Programmer = sdk.Programmer
type RunContext = sdk.RunContext
type TestNode = sdk.TestNode
type TestResult = sdk.TestResult
type UARTConfig = sdk.UARTConfig
type NodeResult = sdk.NodeResult
type InstrumentSet = sdk.InstrumentSet
type InstrumentFlags = sdk.InstrumentFlags
type ProductConfig = sdk.ProductConfig
type DUTIdentifier = sdk.DUTIdentifier
type UARTTransport = sdk.UARTTransport
type Camera = sdk.Camera
type Instrument = sdk.Instrument
type CommandFunc = sdk.CommandFunc
type PhaseRunResult = sdk.PhaseRunResult
type Requirement = sdk.Requirement
type ProgramConfig = sdk.ProgramConfig
type StationYAML = sdk.StationYAML
type BuildManifest = sdk.BuildManifest
type VisionCalibration = sdk.VisionCalibration
type DetectedInstruments = sdk.DetectedInstruments
type InstrumentHealth = sdk.InstrumentHealth
type GoldenManifest = sdk.GoldenManifest
type RunManifest = sdk.RunManifest
type AndroidCamera = sdk.AndroidCamera
type CalibrationSection = sdk.CalibrationSection
type MacCamera = sdk.MacCamera
type InstrumentSpec = sdk.InstrumentSpec
type StationSection = sdk.StationSection
type InstrumentsSection = sdk.InstrumentsSection
type RunSection = sdk.RunSection
type PlatformSection = sdk.PlatformSection
type ProgramEntry = sdk.ProgramEntry
type BleakBridgeBLEHost = sdk.BleakBridgeBLEHost
type DecodeResult = sdk.DecodeResult
type WalltimeDecodeResult = sdk.WalltimeDecodeResult
type AndroidAudioOutput = sdk.AndroidAudioOutput

// Function re-exports
var EmbeddedAudioPath = sdk.EmbeddedAudioPath
var GoldenFirmwareVersion = sdk.GoldenFirmwareVersion
var NewPhaseCtx = sdk.NewPhaseCtx
var Platform = sdk.Platform
var PrefixGroup = sdk.PrefixGroup
var ProgramVersionString = sdk.ProgramVersionString
var RunSingle = sdk.RunSingle
var SaveCachedDevice = sdk.SaveCachedDevice
var SendUARTCommand = sdk.SendUARTCommand
var SetFirmware = sdk.SetFirmware
var SetFirmwareWithHashes = sdk.SetFirmwareWithHashes
var VerifyGoldenManifest = sdk.VerifyGoldenManifest
var SetSystemVolume = sdk.SetSystemVolume
var SetupResult = sdk.SetupResult
var StartAudio = sdk.StartAudio
var StationVersionString = sdk.StationVersionString
var Summarize = sdk.Summarize
var TeardownMeasured = sdk.TeardownMeasured
var TeardownResult = sdk.TeardownResult
var Walk = sdk.Walk
var SetProduct = sdk.SetProduct
var GetProduct = sdk.GetProduct
var RegisterCommand = sdk.RegisterCommand
var RegisterDoctorHook = sdk.RegisterDoctorHook
var RegisterTuneHook = sdk.RegisterTuneHook
var IsPlatformMode = sdk.IsPlatformMode
var HasCredentials = sdk.HasCredentials
var VersionString = sdk.VersionString
var PrintInfo = sdk.PrintInfo
var InitViper = sdk.InitViper
var ValidatePlatformVars = sdk.ValidatePlatformVars
var ParseRunFlags = sdk.ParseRunFlags
var WriteAndUploadResult = sdk.WriteAndUploadResult
var ResolveIdentity = sdk.ResolveIdentity
var ReportErrorRun = sdk.ReportErrorRun
var CmdDescribe = sdk.CmdDescribe
var CmdConfig = sdk.CmdConfig
var CmdUpload = sdk.CmdUpload
var CmdPorts = sdk.CmdPorts
var CmdTranscribe = sdk.CmdTranscribe
var CmdPlayAudio = sdk.CmdPlayAudio
var CmdStopAudio = sdk.CmdStopAudio
var DetectAllInstruments = sdk.DetectAllInstruments
var PrintDetectedInstruments = sdk.PrintDetectedInstruments
var AutoDetectUART = sdk.AutoDetectUART
var VerifyEmbeddedAssets = sdk.VerifyEmbeddedAssets
var EffectiveBaseURL = sdk.EffectiveBaseURL
var GetBuildManifest = sdk.GetBuildManifest
var AppHex = sdk.AppHex
var NetHex = sdk.NetHex
var ActiveProgram = sdk.ActiveProgram
var EnsureCompanionApp = sdk.EnsureCompanionApp
var StopCompanionApp = sdk.StopCompanionApp
var EnsureCompanionAlive = sdk.EnsureCompanionAlive
var StartCompanionLogCapture = sdk.StartCompanionLogCapture
var GetPhaseInfo = sdk.GetPhaseInfo
var GetRegisteredPhases = sdk.GetRegisteredPhases
var GetEmbeddedSpeechWAV = sdk.GetEmbeddedSpeechWAV
var GetEmbeddedAADWakeTone = sdk.GetEmbeddedAADWakeTone
var GetEmbeddedRefText = sdk.GetEmbeddedRefText
var GetCompanionAPK = sdk.GetCompanionAPK
var GetConfigExample = sdk.GetConfigExample
var HttpDoWithRetry = sdk.HttpDoWithRetry
var FindPython = sdk.FindPython
var RunPhaseTestDirect = sdk.RunPhaseTestDirect
var InferComparator = sdk.InferComparator
var FirstNonEmpty = sdk.FirstNonEmpty
var BuildSubunits = sdk.BuildSubunits
var BuildFirmwareHashes = sdk.BuildFirmwareHashes
var ReleaseVersionString = sdk.ReleaseVersionString
var RegisterPhaseForDescribe = sdk.RegisterPhaseForDescribe
var CompanionAPKSize = sdk.CompanionAPKSize
var LoadConfigYAML = sdk.LoadConfigYAML
var SaveConfigYAML = sdk.SaveConfigYAML
var NewAndroidCamera = sdk.NewAndroidCamera
var NewMacCamera = sdk.NewMacCamera
var ParseInstrumentSpec = sdk.ParseInstrumentSpec
var ResetViperState = sdk.ResetViperState
var StartAudioWithInstrument = sdk.StartAudioWithInstrument
var SetupMeasured = sdk.SetupMeasured
var DecodeOpusFrames = sdk.DecodeOpusFrames
var DecodeOpusWalltime = sdk.DecodeOpusWalltime
var CompanionPackage = sdk.CompanionPackage
var CompanionActivity = sdk.CompanionActivity
var CompanionService = sdk.CompanionService
var CompanionPort = sdk.CompanionPort
var NewBleakBridgeBLEHost = sdk.NewBleakBridgeBLEHost
var ParseRingBufferFrames = sdk.ParseRingBufferFrames
var GetMachineInfo = sdk.GetMachineInfo
var CheckNrfjprogDoctor = sdk.CheckNrfjprogDoctor
var CheckPython = sdk.CheckPython
var CheckJLink = sdk.CheckJLink
var FatalExit = sdk.FatalExit
var ToggleBluetooth = sdk.ToggleBluetooth
var CleanupJLinkProcesses = sdk.CleanupJLinkProcesses
var SavePipelineReport = sdk.SavePipelineReport
var ValidateStation = sdk.ValidateStation
var Init = sdk.Init
var CopyMeta = sdk.CopyMeta
var PrintVerdictBanner = sdk.PrintVerdictBanner
var PrintNextSteps = sdk.PrintNextSteps
var PrintTestLine = sdk.PrintTestLine
var PrintPhaseSummaryTable = sdk.PrintPhaseSummaryTable
var EnsureBluetoothOn = sdk.EnsureBluetoothOn
var StartLogCapture = sdk.StartLogCapture
var StopLogCapture = sdk.StopLogCapture
var GetCapturedLog = sdk.GetCapturedLog
var InitLogger = sdk.InitLogger
var SetLogFile = sdk.SetLogFile
var CloseLogger = sdk.CloseLogger
var SLog = sdk.Log
var LogWriter = sdk.LogWriter
var Emit = sdk.Emit
var Emitf = sdk.Emitf
var EmitRaw = sdk.EmitRaw

// nrf package re-exports — flash, UICR, nrfjprog functions
var FlashWithInstruments = nrfsdk.FlashWithInstruments
var FlashDevice = nrfsdk.FlashDevice
var CmdFlash = nrfsdk.CmdFlash
var CheckNrfjprog = nrfsdk.CheckNrfjprog
var DetectProbe = nrfsdk.DetectJLink
var KillJLink = nrfsdk.KillJLink
var RunNrfjprog = nrfsdk.RunNrfjprog
var ReadChipUID = nrfsdk.ReadChipUID
var ReadFICRInfo = nrfsdk.ReadFICRInfo
var ReadUICRSerial = nrfsdk.ReadUICRSerial
var ReadUICRBoardRev = nrfsdk.ReadUICRBoardRev
var WriteUICRBoardRev = nrfsdk.WriteUICRBoardRev
var WriteUICRSerial = nrfsdk.WriteUICRSerial
var DisableSecureAPProtect = nrfsdk.DisableSecureAPProtect
var ReadChipUIDViaInstrument = nrfsdk.ReadChipUIDViaInstrument
var ReadFICRInfoViaInstrument = nrfsdk.ReadFICRInfoViaInstrument
var ReadUICRIdentityViaInstrument = nrfsdk.ReadUICRIdentityViaInstrument
var ReadUICRSerialViaInstrument = nrfsdk.ReadUICRSerialViaInstrument
var ReadUICRBoardRevViaInstrument = nrfsdk.ReadUICRBoardRevViaInstrument
var WriteUICRSerialViaInstrument = nrfsdk.WriteUICRSerialViaInstrument
var WriteUICRBoardRevViaInstrument = nrfsdk.WriteUICRBoardRevViaInstrument
var HasUICRCacheViaInstrument = nrfsdk.HasUICRCacheViaInstrument

func BoardRevUICRWrites(boardRev string) map[uint32]uint32 {
	writes := map[uint32]uint32{
		0x00FF8200: 0x4F4D4931, // "OMI1" magic
		0x00FF8220: uint32(len(boardRev)),
	}
	data := []byte(boardRev)
	for len(data)%4 != 0 {
		data = append(data, 0)
	}
	for i := 0; i < len(data); i += 4 {
		val := uint32(data[i]) | uint32(data[i+1])<<8 | uint32(data[i+2])<<16 | uint32(data[i+3])<<24
		writes[uint32(0x00FF8224+i)] = val
	}
	return writes
}

func UICRIdentityWrites(serial, boardRev string) map[uint32]uint32 {
	writes := map[uint32]uint32{
		0x00FF8200: 0x4F4D4931, // "OMI1" magic
	}
	if serial != "" {
		writes[0x00FF8204] = uint32(len(serial))
		data := []byte(serial)
		for len(data)%4 != 0 {
			data = append(data, 0)
		}
		for i := 0; i < len(data); i += 4 {
			val := uint32(data[i]) | uint32(data[i+1])<<8 | uint32(data[i+2])<<16 | uint32(data[i+3])<<24
			writes[uint32(0x00FF8208+i)] = val
		}
	}
	if boardRev != "" {
		writes[0x00FF8220] = uint32(len(boardRev))
		data := []byte(boardRev)
		for len(data)%4 != 0 {
			data = append(data, 0)
		}
		for i := 0; i < len(data); i += 4 {
			val := uint32(data[i]) | uint32(data[i+1])<<8 | uint32(data[i+2])<<16 | uint32(data[i+3])<<24
			writes[uint32(0x00FF8224+i)] = val
		}
	}
	return writes
}

var VerifyUICRGateViaInstrument = nrfsdk.VerifyUICRGateViaInstrument
var NewSMPClient = nrfsdk.NewSMPClient

type UICRIdentity = nrfsdk.UICRIdentity
type SMPClient = nrfsdk.SMPClient
type SlotInfo = nrfsdk.SlotInfo

const SMPCharUUID = nrfsdk.SMPCharUUID

// Const re-exports
const CapAudio = sdk.CapAudio
const CapBLE = sdk.CapBLE
const CapPower = sdk.CapPower
const CapProgrammer = sdk.CapProgrammer
const CapUART = sdk.CapUART
const CapCamera = sdk.CapCamera
const NotNeeded = sdk.NotNeeded
const Required = sdk.Required
const Optional = sdk.Optional

type BLEDevice = sdk.BLEDevice

// Build-time variables. Set via ldflags at compile time (targeting omi-test-station/station.X).
// init() syncs them into the SDK so its report/upload functions can read them.
var (
	StationID           string
	StationLocation     string
	StationOperator     string
	BoardRev            string
	Version             string
	GitSHA              string
	AppHash             string
	NetHash             string
	BuildMode           string
	ANFBaseURL          string
	ANFProgramID        string
	ANFToken            string
	ANFPublicKey        string
	ANFProductID        string
	ANFRevisionID       string
	ANFStationUUID      string
	ANFSTTProvider      string
	ANFVisionProvider   string
	ANFProgramName      string
	ANFProgramVersion   string
	ANFRevisionName     string
	ANFProductName      string
	ANFUploadURL        string
	ANFBuildTime        string
	ANFProgramReleaseID string
	CompanionVersion    string
	GoldenBaseVersion   string
	MockFWVersion       string
)

func init() {
	SyncBuildVarsToSDK()
}

// SyncBuildVarsToSDK copies local build vars to SDK. Called by init() at startup
// for ldflags, and by tests that modify vars after init (e.g. TestPlatformEnvOverridesLdflags).
func SyncBuildVarsToSDK() {
	sdk.StationID = StationID
	sdk.StationLocation = StationLocation
	sdk.StationOperator = StationOperator
	sdk.BoardRev = BoardRev
	sdk.Version = Version
	sdk.GitSHA = GitSHA
	sdk.AppHash = AppHash
	sdk.NetHash = NetHash
	sdk.BuildMode = BuildMode
	sdk.ANFBaseURL = ANFBaseURL
	sdk.ANFProgramID = ANFProgramID
	sdk.ANFToken = ANFToken
	sdk.ANFPublicKey = ANFPublicKey
	sdk.ANFProductID = ANFProductID
	sdk.ANFRevisionID = ANFRevisionID
	sdk.ANFStationUUID = ANFStationUUID
	sdk.ANFSTTProvider = ANFSTTProvider
	sdk.ANFVisionProvider = ANFVisionProvider
	sdk.ANFProgramName = ANFProgramName
	sdk.ANFProgramVersion = ANFProgramVersion
	sdk.ANFRevisionName = ANFRevisionName
	sdk.ANFProductName = ANFProductName
	sdk.ANFUploadURL = ANFUploadURL
	sdk.ANFBuildTime = ANFBuildTime
	sdk.ANFProgramReleaseID = ANFProgramReleaseID
	sdk.CompanionVersion = CompanionVersion
	sdk.GoldenBaseVersion = GoldenBaseVersion
	sdk.MockFWVersion = MockFWVersion
}

func SyncBuildVarsFromSDK() {
	StationID = sdk.StationID
	StationLocation = sdk.StationLocation
	StationOperator = sdk.StationOperator
	BoardRev = sdk.BoardRev
	Version = sdk.Version
	GitSHA = sdk.GitSHA
	AppHash = sdk.AppHash
	NetHash = sdk.NetHash
	BuildMode = sdk.BuildMode
	ANFBaseURL = sdk.ANFBaseURL
	ANFProgramID = sdk.ANFProgramID
	ANFToken = sdk.ANFToken
	ANFPublicKey = sdk.ANFPublicKey
	ANFProductID = sdk.ANFProductID
	ANFRevisionID = sdk.ANFRevisionID
	ANFStationUUID = sdk.ANFStationUUID
	ANFSTTProvider = sdk.ANFSTTProvider
	ANFVisionProvider = sdk.ANFVisionProvider
	ANFProgramName = sdk.ANFProgramName
	ANFProgramVersion = sdk.ANFProgramVersion
	ANFRevisionName = sdk.ANFRevisionName
	ANFProductName = sdk.ANFProductName
	ANFUploadURL = sdk.ANFUploadURL
	ANFBuildTime = sdk.ANFBuildTime
	ANFProgramReleaseID = sdk.ANFProgramReleaseID
	CompanionVersion = sdk.CompanionVersion
	GoldenBaseVersion = sdk.GoldenBaseVersion
	MockFWVersion = sdk.MockFWVersion
}
