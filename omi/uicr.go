package omi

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
