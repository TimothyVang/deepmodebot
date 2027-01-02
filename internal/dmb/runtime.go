package dmb

// runtimeName says what the program is built with. Release manifests record it.
const runtimeName = "go"

// runtimeMarker is what dmb --runtime prints. Installers also look for it inside the executable.
const runtimeMarker = "deepmodebot-runtime:" + runtimeName
