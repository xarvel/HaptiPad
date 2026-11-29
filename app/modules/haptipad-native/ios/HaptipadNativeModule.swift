// HaptiPad on iOS: a UDP NWConnection to the bridge, NWBrowser discovery of "_haptipad._udp"
// (each service is resolved to host:port through a throwaway connection), and Core Haptics:
// transient events for clicks, a looping continuous player with live intensity for rumble.
import CoreHaptics
import ExpoModulesCore
import Network
import Security

public class HaptipadNativeModule: Module {
  private let netQueue = DispatchQueue(label: "me.xarvel.haptipad.udp", qos: .userInteractive)
  private let lock = NSLock()
  private var connection: NWConnection?
  private var browser: NWBrowser?
  private var resolvers: [String: NWConnection] = [:]
  private var services: [String: [String: Any]] = [:]
  private let haptics = HapticsEngine()

  public func definition() -> ModuleDefinition {
    Name("HaptipadNative")

    Events("onMessage", "onServices", "onDiscoveryError")

    Function("udpOpen") { () -> Int in
      return 0  // NWConnection binds lazily; the local port is not needed on iOS
    }

    AsyncFunction("udpSetTarget") { (host: String, port: Int) -> Bool in
      self.setTarget(host: host, port: port)
      return true
    }

    Function("udpSend") { (data: Data) -> Bool in
      guard let c = self.currentConnection() else { return false }
      c.send(content: data, completion: .idempotent)
      return true
    }

    Function("udpClose") {
      self.replaceConnection(with: nil)
    }

    // the system random generator, for pairing and session keys; throws rather than fall back
    Function("randomBytes") { (count: Int) throws -> Data in
      guard count > 0 && count <= 1024 else { throw RandomBytesError() }
      var data = Data(count: count)
      let status = data.withUnsafeMutableBytes { buf in
        SecRandomCopyBytes(kSecRandomDefault, count, buf.baseAddress!)
      }
      guard status == errSecSuccess else { throw RandomBytesError() }
      return data
    }

    Function("startDiscovery") { (type: String) in
      self.netQueue.async { self.startBrowsing(type) }
    }

    Function("stopDiscovery") {
      self.netQueue.async { self.stopBrowsing() }
    }

    Function("hapticsInfo") { () -> [String: Bool] in
      return self.haptics.info()
    }

    Function("hapticPlay") { (kind: String, intensity: Double) in
      self.haptics.play(kind, intensity: Float(intensity))
    }

    Function("hapticTrigger") { (level: Double, intensity: Double) in
      self.haptics.trigger(Float(level), intensity: Float(intensity))
    }

    Function("hapticRumble") { (left: Int, right: Int) in
      self.haptics.rumble(left: left, right: right)
    }

    Function("hapticStop") {
      self.haptics.stop()
    }

    OnAppEntersBackground {
      self.haptics.stop()
    }

    OnAppBecomesActive {
      self.haptics.wake()
    }

    // the controller's touch surface: touches with their size (HaptipadTouchView.swift)
    View(HaptipadTouchView.self) {
      Events("onTouches")
    }

    OnDestroy {
      self.replaceConnection(with: nil)
      self.netQueue.async { self.stopBrowsing() }
      self.haptics.stop()
    }
  }

  // MARK: - UDP

  private func currentConnection() -> NWConnection? {
    lock.lock()
    defer { lock.unlock() }
    return connection
  }

  private func replaceConnection(with new: NWConnection?) {
    lock.lock()
    let old = connection
    connection = new
    lock.unlock()
    old?.cancel()
  }

  private func setTarget(host: String, port: Int) {
    guard let p = NWEndpoint.Port(rawValue: UInt16(clamping: port)) else { return }
    let c = NWConnection(host: NWEndpoint.Host(host), port: p, using: .udp)
    c.stateUpdateHandler = { [weak self, weak c] state in
      guard let self = self, let c = c, self.currentConnection() === c else { return }
      if case .failed = state {
        // e.g. the network changed: make a fresh connection to the same place
        self.netQueue.asyncAfter(deadline: .now() + 1) { [weak self] in
          guard let self = self, self.currentConnection() === c else { return }
          self.setTarget(host: host, port: port)
        }
      }
    }
    replaceConnection(with: c)
    c.start(queue: netQueue)
    receive(on: c)
  }

  private func receive(on c: NWConnection) {
    c.receiveMessage { [weak self, weak c] data, _, _, error in
      guard let self = self, let c = c, self.currentConnection() === c else { return }
      if let data = data, !data.isEmpty {
        self.sendEvent("onMessage", ["bytes": data.map { Int($0) }])
      }
      if error == nil {
        self.receive(on: c)
      } else {
        // "connection refused" while the bridge is down: keep listening
        self.netQueue.asyncAfter(deadline: .now() + 1) { [weak self, weak c] in
          guard let self = self, let c = c, self.currentConnection() === c else { return }
          self.receive(on: c)
        }
      }
    }
  }

  // MARK: - Discovery (netQueue only)

  private func startBrowsing(_ type: String) {
    stopBrowsing()
    let parameters = NWParameters()
    parameters.includePeerToPeer = false
    let b = NWBrowser(for: .bonjour(type: type, domain: nil), using: parameters)
    b.browseResultsChangedHandler = { [weak self] results, _ in
      self?.handle(results)
    }
    b.stateUpdateHandler = { [weak self] state in
      switch state {
      case .failed(let error), .waiting(let error):
        self?.sendEvent("onDiscoveryError", ["message": "\(error)"])
      default:
        break
      }
    }
    b.start(queue: netQueue)
    browser = b
  }

  private func stopBrowsing() {
    browser?.cancel()
    browser = nil
    for (_, c) in resolvers { c.cancel() }
    resolvers.removeAll()
    services.removeAll()
  }

  private func handle(_ results: Set<NWBrowser.Result>) {
    var names = Set<String>()
    for result in results {
      guard case let .service(name, _, _, _) = result.endpoint else { continue }
      names.insert(name)
      if services[name] == nil && resolvers[name] == nil {
        resolve(name: name, endpoint: result.endpoint)
      }
    }
    for name in Array(services.keys) where !names.contains(name) {
      services[name] = nil
    }
    for (name, c) in resolvers where !names.contains(name) {
      c.cancel()
      resolvers[name] = nil
    }
    emitServices()
  }

  private func resolve(name: String, endpoint: NWEndpoint) {
    let parameters = NWParameters.udp
    if let ip = parameters.defaultProtocolStack.internetProtocol as? NWProtocolIP.Options {
      ip.version = .v4
    }
    let c = NWConnection(to: endpoint, using: parameters)
    resolvers[name] = c
    c.stateUpdateHandler = { [weak self, weak c] state in
      guard let self = self, let c = c else { return }
      switch state {
      case .ready:
        if case let .hostPort(host, port)? = c.currentPath?.remoteEndpoint {
          self.services[name] = ["name": name, "host": self.hostString(host), "port": Int(port.rawValue)]
          self.emitServices()
        }
        c.cancel()
        if self.resolvers[name] === c { self.resolvers[name] = nil }
      case .failed, .cancelled:
        if self.resolvers[name] === c { self.resolvers[name] = nil }
      default:
        break
      }
    }
    c.start(queue: netQueue)
  }

  private func hostString(_ host: NWEndpoint.Host) -> String {
    switch host {
    case .ipv4(let address):
      return "\(address)"
    case .ipv6(let address):
      return "\(address)"
    case .name(let name, _):
      return name
    @unknown default:
      return "\(host)"
    }
  }

  private func emitServices() {
    sendEvent("onServices", ["services": Array(services.values)])
  }
}

/// Core Haptics on its own queue. Clicks are transient events; rumble is one looping continuous
/// player whose intensity and sharpness follow the game's two motors.
final class HapticsEngine {
  private let queue = DispatchQueue(label: "me.xarvel.haptipad.haptics", qos: .userInteractive)
  private let supported = CHHapticEngine.capabilitiesForHardware().supportsHaptics
  private var engine: CHHapticEngine?
  private var rumblePlayer: CHHapticAdvancedPatternPlayer?
  private var lastRumble = Date.distantPast
  private var watchdog: DispatchSourceTimer?

  init() {
    queue.async { self.startEngine() }
  }

  func info() -> [String: Bool] {
    return ["supported": supported, "amplitude": supported, "primitives": supported]
  }

  func wake() {
    queue.async { try? self.engine?.start() }
  }

  private func startEngine() {
    guard supported else { return }
    do {
      let e = try CHHapticEngine()
      e.playsHapticsOnly = true
      e.isAutoShutdownEnabled = false
      e.resetHandler = { [weak self] in
        self?.queue.async {
          self?.rumblePlayer = nil
          try? self?.engine?.start()
        }
      }
      e.stoppedHandler = { [weak self] _ in
        self?.queue.async { self?.rumblePlayer = nil }
      }
      try e.start()
      engine = e
    } catch {
      engine = nil
    }
  }

  func play(_ kind: String, intensity: Float) {
    queue.async {
      let i = max(0, min(1, intensity))
      guard i > 0 else { return }
      switch kind {
      case "press": self.transients([(0, 0.75 * i, 0.85)])
      case "release": self.transients([(0, 0.35 * i, 0.9)])
      case "tick": self.transients([(0, 0.45 * i, 1.0)])
      case "edge": self.transients([(0, 0.65 * i, 0.6)])
      case "heavy": self.transients([(0, 1.0 * i, 0.25)])
      case "success": self.transients([(0, 0.6 * i, 0.7), (0.08, 0.95 * i, 0.9)])
      case "warning": self.transients([(0, 0.8 * i, 0.5), (0.14, 0.8 * i, 0.5)])
      case "error": self.transients([(0, 1.0 * i, 0.2), (0.12, 0.8 * i, 0.2), (0.24, 0.6 * i, 0.2)])
      default: break
      }
    }
  }

  func trigger(_ level: Float, intensity: Float) {
    queue.async {
      let l = max(0, min(1, level))
      let i = max(0, min(1, intensity))
      guard i > 0 else { return }
      if l >= 0.999 {
        self.transients([(0, 1.0 * i, 0.55)])  // the "break" of a fully pulled trigger
      } else {
        self.transients([(0, (0.2 + 0.6 * l) * i, 0.3 + 0.5 * l)])
      }
    }
  }

  private func transients(_ events: [(TimeInterval, Float, Float)]) {
    guard let engine = engine else { return }
    let hapticEvents = events.map { e in
      CHHapticEvent(eventType: .hapticTransient, parameters: [
        CHHapticEventParameter(parameterID: .hapticIntensity, value: e.1),
        CHHapticEventParameter(parameterID: .hapticSharpness, value: e.2),
      ], relativeTime: e.0)
    }
    do {
      let pattern = try CHHapticPattern(events: hapticEvents, parameters: [])
      let player = try engine.makePlayer(with: pattern)
      try player.start(atTime: CHHapticTimeImmediate)
    } catch {
      try? engine.start()
    }
  }

  func rumble(left: Int, right: Int) {
    queue.async {
      guard let engine = self.engine else { return }
      let strong = Float(max(0, min(65535, left))) / 65535
      let weak = Float(max(0, min(65535, right))) / 65535
      let level = max(strong, weak * 0.8)
      if level < 0.03 {
        self.stopRumble()
        return
      }
      self.lastRumble = Date()
      let sharpness = weak / max(0.001, strong + weak)  // 0 = deep thump, 1 = buzz
      do {
        if self.rumblePlayer == nil {
          let event = CHHapticEvent(eventType: .hapticContinuous, parameters: [
            CHHapticEventParameter(parameterID: .hapticIntensity, value: 1),
            CHHapticEventParameter(parameterID: .hapticSharpness, value: 0.4),
          ], relativeTime: 0, duration: 30)
          let p = try engine.makeAdvancedPlayer(with: CHHapticPattern(events: [event], parameters: []))
          p.loopEnabled = true
          try p.start(atTime: CHHapticTimeImmediate)
          self.rumblePlayer = p
        }
        try self.rumblePlayer?.sendParameters([
          CHHapticDynamicParameter(parameterID: .hapticIntensityControl, value: 0.3 + 0.7 * level, relativeTime: 0),
          CHHapticDynamicParameter(parameterID: .hapticSharpnessControl, value: sharpness * 0.8 - 0.4,
                                   relativeTime: 0),
        ], atTime: CHHapticTimeImmediate)
      } catch {
        self.rumblePlayer = nil
      }
      self.armWatchdog()
    }
  }

  func stop() {
    queue.async { self.stopRumble() }
  }

  private func armWatchdog() {
    guard watchdog == nil else { return }
    let t = DispatchSource.makeTimerSource(queue: queue)
    t.schedule(deadline: .now() + 0.25, repeating: 0.25)
    t.setEventHandler { [weak self] in
      guard let self = self else { return }
      if Date().timeIntervalSince(self.lastRumble) > 1.5 { self.stopRumble() }
    }
    t.resume()
    watchdog = t
  }

  private func stopRumble() {
    try? rumblePlayer?.stop(atTime: CHHapticTimeImmediate)
    rumblePlayer = nil
    watchdog?.cancel()
    watchdog = nil
  }
}

struct RandomBytesError: Error, CustomStringConvertible {
  var description: String { "the system random generator failed" }
}
