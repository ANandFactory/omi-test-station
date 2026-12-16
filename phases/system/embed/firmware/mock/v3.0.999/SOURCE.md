# v3.0.999 Lightweight OTA Mock DFU

Source: omi-cv1-firmware repo (ssh://vps/home/claude/git/omi-cv1-firmware.git)
Tag: v3.0.24 (locked to omi repo Omi_CV1_v3.0.24, commit 2fd0a9d94f)
Built by: ace (Mac Mini, 2026-12-08)

Build command:
  make firmware-build-ota-mock

Overlay (env/ota-mock.conf):
  CONFIG_BT_DIS_FW_REV_STR="3.0.999"
  CONFIG_AUDIO=n, CONFIG_AUDIO_DMIC=n, CONFIG_OMI_CODEC_OPUS=n
  CONFIG_OMI_ENABLE_SD=n, CONFIG_OMI_ENABLE_OFFLINE_STORAGE=n
  CONFIG_DISK_ACCESS=n, CONFIG_DISK_DRIVER_SDMMC=n
  CONFIG_LSM6DSL=n, CONFIG_SENSOR=n
  CONFIG_OMI_ENABLE_HAPTIC=n, CONFIG_OMI_ENABLE_RFSW_CTRL=n
  CONFIG_OMI_ENABLE_T5838_AAD=n, CONFIG_OMI_ENABLE_MONITOR=n

Result:
  APP (omi.signed.bin): 168,844 bytes (down from 248,632 = 32% smaller)
  DFU zip: 123,684 bytes (APP only, no net core — net core unchanged during OTA)
  Previous zip: 340KB (APP + NET) → 124KB (APP only) = 64% smaller transfer
