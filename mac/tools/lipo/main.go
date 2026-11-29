// lipo joins thin Mach-O executables into one universal file, like `lipo -create` on a Mac,
// so the universal HaptiPad.app can be built on Linux too. Each slice keeps its own code
// signature (the Go linker ad-hoc signs arm64 binaries).
//
// Usage: go run ./tools/lipo OUT THIN...
package main

import (
	"bytes"
	"debug/macho"
	"encoding/binary"
	"fmt"
	"os"
)

func main() {
	if len(os.Args) < 4 {
		fmt.Fprintln(os.Stderr, "usage: lipo OUT THIN1 THIN2 ...")
		os.Exit(2)
	}
	if err := create(os.Args[1], os.Args[2:]); err != nil {
		fmt.Fprintln(os.Stderr, "lipo:", err)
		os.Exit(1)
	}
}

type slice struct {
	cpu, sub uint32
	align    uint32 // log2
	data     []byte
}

func create(out string, inputs []string) error {
	var slices []slice
	for _, p := range inputs {
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		f, err := macho.NewFile(bytes.NewReader(data))
		if err != nil {
			return fmt.Errorf("%s: not a thin Mach-O file: %w", p, err)
		}
		align := uint32(12) // 4 KiB pages
		if f.Cpu == macho.CpuArm64 {
			align = 14 // 16 KiB pages
		}
		for _, s := range slices {
			if s.cpu == uint32(f.Cpu) {
				return fmt.Errorf("%s: two slices for %v", p, f.Cpu)
			}
		}
		slices = append(slices, slice{uint32(f.Cpu), f.SubCpu, align, data})
	}

	be := binary.BigEndian
	head := make([]byte, 8+20*len(slices))
	be.PutUint32(head[0:], macho.MagicFat)
	be.PutUint32(head[4:], uint32(len(slices)))
	offsets := make([]uint32, len(slices))
	end := uint32(len(head))
	for i, s := range slices {
		a := uint32(1) << s.align
		end = (end + a - 1) &^ (a - 1)
		offsets[i] = end
		end += uint32(len(s.data))
		e := head[8+20*i:]
		be.PutUint32(e[0:], s.cpu)
		be.PutUint32(e[4:], s.sub)
		be.PutUint32(e[8:], offsets[i])
		be.PutUint32(e[12:], uint32(len(s.data)))
		be.PutUint32(e[16:], s.align)
	}
	file := make([]byte, end)
	copy(file, head)
	for i, s := range slices {
		copy(file[offsets[i]:], s.data)
	}
	if err := os.WriteFile(out, file, 0o755); err != nil {
		return err
	}

	// read it back the way the system will
	ff, err := macho.OpenFat(out)
	if err != nil {
		return fmt.Errorf("result does not parse: %w", err)
	}
	defer ff.Close()
	if len(ff.Arches) != len(slices) {
		return fmt.Errorf("result has %d slices, want %d", len(ff.Arches), len(slices))
	}
	for i, a := range ff.Arches {
		if !bytes.Equal(file[a.Offset:a.Offset+a.Size], slices[i].data) {
			return fmt.Errorf("slice %d differs from its input", i)
		}
		fmt.Printf("%s: %v, %d bytes at %d\n", out, a.Cpu, a.Size, a.Offset)
	}
	return nil
}
