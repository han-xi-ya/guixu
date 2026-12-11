package main

// Regenerate the resource objects after replacing assets/logo.ico.
//go:generate go run github.com/akavel/rsrc@v0.10.2 -arch amd64 -ico ../../assets/logo.ico -o icon_windows_amd64.syso
//go:generate go run github.com/akavel/rsrc@v0.10.2 -arch arm64 -ico ../../assets/logo.ico -o icon_windows_arm64.syso
//go:generate go run github.com/akavel/rsrc@v0.10.2 -arch 386 -ico ../../assets/logo.ico -o icon_windows_386.syso
