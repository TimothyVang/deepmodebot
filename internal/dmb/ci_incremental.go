package dmb

import (
	"encoding/hex"
	"math"
	"strconv"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

type CiEntry struct {
	Stamp    string `json:"stamp,required"`
	Identity string `json:"identity,required"`
}

type CiDepStore struct {
	Version uint32                  `json:"version,required"`
	Root    string                  `json:"root,required"`
	Entries rt.Map[string, CiEntry] `json:"entries,required"`
}

type CiEnvelope struct {
	Data     string `json:"data,required"`
	Checksum string `json:"checksum,required"`
}

type CiDependencies struct {
	Old     rt.Map[string, CiEntry]
	Current rt.Map[string, CiEntry]
}

const ciDepFile string = ".scratch/dmb-ci-dependencies-v1.json"

func ciDepValid(identity string) bool {
	pieces := rt.Split(identity, ":")
	if len(pieces) != 2 || len(pieces[1]) != 64 {
		return false
	}
	if _, err := rt.ParseUint(pieces[0], uint32(math.MaxUint32)); err != nil {
		return false
	}
	for c := range rt.Chars(pieces[1]) {
		if !(c >= 48 && c <= 57 || c >= 97 && c <= 102) {
			return false
		}
	}
	return true
}

func ciDepLoad(h *Host, root string) CiDependencies {
	empty := CiDependencies{}
	path := nativeJoin(root, ciDepFile)
	if cqSymlink(h, path) || cqSymlink(h, nativeJoin(root, ".scratch")) {
		return empty
	}
	raw, err := h.Fs.ReadText(path)
	if err != nil {
		return empty
	}
	envelope, err := jsonx.Decode[CiEnvelope](raw)
	if err != nil {
		return empty
	}
	if hex.EncodeToString(rt.SHA256([]byte(envelope.Data))) != envelope.Checksum {
		return empty
	}
	store, err := jsonx.Decode[CiDepStore](envelope.Data)
	if err != nil {
		return empty
	}
	if store.Version != 1 || store.Root != root {
		return empty
	}
	for _, key := range store.Entries.Keys() {
		found := store.Entries.Lookup(key)
		if found == nil {
			return empty
		}
		entry := *found
		if !ciDepValid(entry.Identity) {
			return empty
		}
	}
	return CiDependencies{Old: store.Entries}
}

func ciDepSave(h *Host, root string, cache CiDependencies) {
	path := nativeJoin(root, ciDepFile)
	if cqSymlink(h, path) || cqSymlink(h, nativeJoin(root, ".scratch")) {
		return
	}
	if _, err := scratchDir(h, root); err != nil {
		return
	}
	data := jsonx.Encode(CiDepStore{Version: 1, Root: root, Entries: rt.Clone(cache.Current)})
	raw := jsonx.Encode(CiEnvelope{Checksum: hex.EncodeToString(rt.SHA256([]byte(data))), Data: data})
	_ = h.Fs.WriteAtomic(path, []byte(raw))
}

func ciDepIdentity(h *Host, path, rel string, cache *CiDependencies) *string {
	found := ciStamp(h, path)
	if found == nil {
		return ciFileIdentity(h, path)
	}
	if found2 := cache.Old.Lookup(rel); found2 != nil && found2.Stamp == *found {
		identity := found2.Identity
		cache.Current.Insert(rel, CiEntry{Stamp: *found, Identity: identity})
		return new(identity)
	}
	found3 := ciFileIdentity(h, path)
	if found3 == nil {
		return nil
	}
	identity := *found3
	found4 := ciStamp(h, path)
	if found4 == nil {
		return nil
	}
	if *found4 != *found {
		return nil
	}
	if ciDepValid(identity) {
		cache.Current.Insert(rel, CiEntry{Stamp: *found, Identity: identity})
	}
	return new(identity)
}

func ciWide(path string) []uint16 {
	var data []uint16
	for c := range rt.Chars(path) {
		if c < 65536 {
			data = append(data, uint16(c))
		} else {
			data = append(data, uint16(0xd800+(c-65536)/1024))
			data = append(data, uint16(0xdc00+(c-65536)%1024))
		}
	}
	data = append(data, 0)
	return data
}

func ciReadonly(path string) uint16 {
	attrs := CiVolumesAttributes(ciWide(path))
	if attrs == uint32(math.MaxUint32) {
		return 0
	}
	return uint16(attrs % 2)
}

func ciNtfsStamp(path string) *string {
	name := ciWide(path)
	volume := rt.Filled[uint16](32768, 0)
	if CiVolumesRoot(name, &volume, 32768) == 0 || CiVolumesDriveType(volume) != 3 {
		return nil
	}
	fs := rt.Filled[uint16](32, 0)
	if CiVolumesInfo(volume, 0, 0, 0, 0, 0, &fs, 32) == 0 {
		return nil
	}
	if fs[0] != 78 || fs[1] != 84 || fs[2] != 70 || fs[3] != 83 || fs[4] != 0 {
		return nil
	}
	fd := CiVolumesOpen(name, 128, 7, 0, 3, 0, 0)
	if fd == math.MaxInt {
		return nil
	}
	defer func() {
		CiVolumesClose(fd)
	}()
	id := rt.Filled[uint32](13, 0)
	basic := rt.Filled[int](5, 0)
	if CiVolumesID(fd, &id) == 0 || CiVolumesBasic(fd, 0, &basic, 40) == 0 {
		return nil
	}
	return new(strconv.Itoa(int(id[7])) + ":" + strconv.Itoa(int(id[11])) + ":" + strconv.Itoa(int(id[12])) + ":" + strconv.Itoa(int(id[8])) + ":" + strconv.Itoa(int(id[9])) + ":" + strconv.Itoa(basic[4]%4294967296) + ":" + strconv.Itoa(basic[0]) + ":" + strconv.Itoa(basic[2]) + ":" + strconv.Itoa(basic[3]))
}

func ciStamp(h *Host, path string) *string {
	meta, err := h.Fs.Lstat(path)
	if err != nil {
		return nil
	}
	if meta.Kind != sys.KindFile || meta.Changed.Ns == 0 || meta.Dev == 0 {
		return nil
	}
	if sys.Target() == sys.Windows {
		return ciNtfsStamp(path)
	}
	if sys.Target() != sys.Linux {
		return nil
	}
	name, err := sys.CString(path)
	if err != nil {
		return nil
	}
	data := rt.Filled[int](32, 0)
	if CiVolumesStatfs(name, &data) != 0 {
		return nil
	}
	magic := data[0]
	if magic != 0xef53 && magic != 0x58465342 && magic != 0x9123683e && magic != 0x01021994 {
		return nil
	}
	m := meta.Modified.Ns
	c := meta.Changed.Ns
	return new(strconv.Itoa(meta.Dev) + ":" + strconv.Itoa(meta.Inode) + ":" + strconv.Itoa(int(meta.Mode)) + ":" + strconv.Itoa(meta.Len) + ":" + strconv.FormatInt(m/1000000000, 10) + ":" + strconv.FormatInt(m%1000000000, 10) + ":" + strconv.FormatInt(c/1000000000, 10) + ":" + strconv.FormatInt(c%1000000000, 10))
}

func ciAliasChar(data []byte, unit uint32, end int, i *int, out *string) bool {
	if unit >= 0xd800 && unit <= 0xdbff {
		if *i == end {
			return false
		}
		low := uint32(data[*i]) + uint32(data[*i+1])*256
		*i += 2
		if low < 0xdc00 || low > 0xdfff {
			return false
		}
		*out += string(rune(uint32(65536 + (unit-0xd800)*1024 + (low - 0xdc00))))
	} else {
		if unit >= 0xdc00 && unit <= 0xdfff {
			return false
		}
		*out += string(rune(uint32(unit)))
	}
	return true
}

func ciAliasTarget(data []byte) *string {
	if len(data) < 12 || data[0] != 27 || data[1] != 0 || data[2] != 0 || data[3] != 128 {
		return nil
	}
	end := 8 + int(data[4]) + 256*int(data[5])
	if end > len(data) || end%2 != 0 {
		return nil
	}
	fields := 0
	out := ""
	i := 12
	for i < end {
		unit := uint32(data[i]) + uint32(data[i+1])*256
		i += 2
		if unit == 0 {
			if fields == 2 {
				break
			}
			fields++
		} else if fields == 2 && !ciAliasChar(data, unit, end, &i, &out) {
			return nil
		}
	}
	if out == "" {
		return nil
	}
	return new(out)
}

func ciAppAlias(h *Host, path string) *rt.Tuple2[string, string] {
	if sys.Target() != sys.Windows {
		return nil
	}
	name := ciWide(path)
	attrs := CiVolumesAttributes(name)
	if attrs == uint32(math.MaxUint32) || attrs/1024%2 == 0 {
		return nil
	}
	fd := CiVolumesOpen(name, 0, 7, 0, 3, 0x00200000, 0)
	if fd == math.MaxInt {
		return nil
	}
	defer func() {
		CiVolumesClose(fd)
	}()
	bytesValue := rt.Filled[byte](16384, 0)
	count := rt.Filled[uint32](1, 0)
	if CiVolumesIoctl(fd, 0x900a8, 0, 0, &bytesValue, 16384, &count, 0) == 0 {
		return nil
	}
	size := int(count[0])
	if size > len(bytesValue) {
		return nil
	}
	found := ciAliasTarget(bytesValue[:size])
	if found == nil {
		return nil
	}
	target := *found
	if !rt.IsAbsolute(target) {
		return nil
	}
	info, err := h.Fs.StatFollow(target)
	if err != nil {
		return nil
	}
	if info.Kind != sys.KindFile {
		return nil
	}
	return new(rt.Tuple2[string, string]{A: target, B: hex.EncodeToString(rt.SHA256(bytesValue[:size]))})
}
