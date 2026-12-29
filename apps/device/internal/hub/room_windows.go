package hub

import "golang.org/x/sys/windows"

// free is how many bytes this person may still write to the disk of a folder.
func free(folder string) (int64, error) {
	at, err := windows.UTF16PtrFromString(folder)
	if err != nil {
		return 0, err
	}
	var left uint64
	err = windows.GetDiskFreeSpaceEx(at, &left, nil, nil)
	return int64(left), err //nolint:gosec // no disk has as many
}
