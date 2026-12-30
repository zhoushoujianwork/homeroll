// Observe activation and on-screen window metadata only. Never capture the desktop.
import AppKit
import CoreGraphics
import Foundation

let target = CommandLine.arguments[1]
let stop = CommandLine.arguments[2]
let workspace = NSWorkspace.shared
var pids = Set<pid_t>()
var activated = false
var visible = false
var samples = 0
var errors = 0
var last = workspace.frontmostApplication?.processIdentifier
var changes = 0
let observer = workspace.notificationCenter.addObserver(
    forName: NSWorkspace.didActivateApplicationNotification, object: nil, queue: .main
) { event in
    if let app = event.userInfo?[NSWorkspace.applicationUserInfoKey] as? NSRunningApplication,
       app.bundleIdentifier == target {
        activated = true
    }
}
func sample() {
    let apps = NSRunningApplication.runningApplications(withBundleIdentifier: target)
    for app in apps {
        pids.insert(app.processIdentifier)
        if app.isActive { activated = true }
    }
    let current = workspace.frontmostApplication
    if current?.bundleIdentifier == target { activated = true }
    if current?.processIdentifier != last { changes += 1; last = current?.processIdentifier }
    guard let windows = CGWindowListCopyWindowInfo([.optionOnScreenOnly, .excludeDesktopElements],
                                                   kCGNullWindowID) as? [[String: Any]] else {
        errors += 1
        return
    }
    for window in windows {
        guard let pid = window[kCGWindowOwnerPID as String] as? Int32 else { continue }
        if pids.contains(pid) || NSRunningApplication(processIdentifier: pid)?.bundleIdentifier == target {
            visible = true
        }
    }
    samples += 1
}
sample()
// Do not start a hidden test app if WindowServer is unavailable.
// A successful Swift launch alone says nothing about screen observation.
guard errors == 0, samples > 0, last != nil else {
    workspace.notificationCenter.removeObserver(observer)
    print("unavailable")
    exit(1)
}
print("ready")
fflush(stdout)
while !FileManager.default.fileExists(atPath: stop) && getppid() != 1 {
    RunLoop.current.run(until: Date().addingTimeInterval(0.05))
    autoreleasepool { sample() }
}
workspace.notificationCenter.removeObserver(observer)
let result: [String: Any] = ["samples": samples, "activation": activated, "visible": visible,
    "observed_processes": pids.count, "desktop_focus_changes": changes, "errors": errors,
    "remaining": NSRunningApplication.runningApplications(withBundleIdentifier: target).count]
print(String(data: try JSONSerialization.data(withJSONObject: result), encoding: .utf8)!)
