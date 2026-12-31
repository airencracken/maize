package rescue

import (
	"io"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestNativeKernelCheck(t *testing.T) {
	dir := t.TempDir()
	const common = "CONFIG_BLK_DEV_INITRD=y\nCONFIG_BINFMT_ELF=y\nCONFIG_BINFMT_SCRIPT=y\nCONFIG_DEVTMPFS=y\nCONFIG_TTY=y\nCONFIG_PROC_FS=y\nCONFIG_SYSFS=y\n"
	full := write(t, filepath.Join(dir, "ok"), []byte(common+"CONFIG_EXT4_FS=y\n"))
	check, err := CheckKernel(t.Context(), full, []string{"EXT4_FS", "CONFIG_EXT4_FS"})
	if err != nil || len(check.Missing) > 0 || len(check.Required) != 8 {
		t.Fatal(check, err)
	}
	if _, err := CheckKernel(t.Context(), full, []string{"EXT4_FS=y"}); err == nil {
		t.Fatal("accepted assignment as symbol")
	}
	partial := write(t, filepath.Join(dir, "partial"), []byte(common+"CONFIG_EXT4_FS=m\n# CONFIG_BLK_DEV_NVME is not set\n"))
	check, err = CheckKernel(t.Context(), partial, []string{"EXT4_FS", "BLK_DEV_NVME", "VIRTIO_BLK"})
	if err != nil || !slices.Equal(check.Missing, []string{"CONFIG_EXT4_FS=m", "CONFIG_BLK_DEV_NVME=n", "CONFIG_VIRTIO_BLK=absent"}) {
		t.Fatal(check, err)
	}
	p := Plan{BusyBox: "busybox", Output: filepath.Join(dir, "blocked"), Kernel: check}
	if p.Build(t.Context(), io.Discard) == nil {
		t.Fatal("wrote incompatible image")
	}
	if _, err := os.Stat(p.Output); !os.IsNotExist(err) {
		t.Fatal("left output", err)
	}
}
