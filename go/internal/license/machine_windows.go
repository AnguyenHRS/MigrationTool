package license

import "golang.org/x/sys/windows/registry"

// machineID: the MachineGuid Windows sets at install; the 64-bit view, so a 32-bit build
// reads the same value.
func machineID() (string, error) {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, `SOFTWARE\Microsoft\Cryptography`,
		registry.QUERY_VALUE|registry.WOW64_64KEY)
	if err != nil {
		return "", err
	}
	defer k.Close()
	v, _, err := k.GetStringValue("MachineGuid")
	return v, err
}
