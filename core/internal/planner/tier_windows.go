package planner

import (
	"os"

	"golang.org/x/sys/windows"
)

func tierVolume(path string, _ os.FileInfo) (uint64, error) {
	f, err := os.Open(path)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	var data windows.ByHandleFileInformation
	if err = windows.GetFileInformationByHandle(windows.Handle(f.Fd()), &data); err != nil {
		return 0, err
	}
	return uint64(data.VolumeSerialNumber), nil
}
