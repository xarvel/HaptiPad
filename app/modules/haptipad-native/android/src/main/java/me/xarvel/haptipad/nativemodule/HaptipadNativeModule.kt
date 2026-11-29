package me.xarvel.haptipad.nativemodule

// HaptiPad on Android: a UDP socket to the bridge, NSD discovery of "_haptipad._udp", and the
// haptics: VibrationEffect composition primitives for clicks, an amplitude waveform for rumble.
// All haptics run on their own HandlerThread so the UI thread (Skia, touches) never waits on them.

import android.content.Context
import android.media.AudioAttributes
import android.net.nsd.NsdManager
import android.net.nsd.NsdServiceInfo
import android.os.Build
import android.os.Handler
import android.os.HandlerThread
import android.os.Looper
import android.os.VibrationAttributes
import android.os.VibrationEffect
import android.os.Vibrator
import android.os.VibratorManager
import expo.modules.kotlin.modules.Module
import expo.modules.kotlin.modules.ModuleDefinition
import java.net.DatagramPacket
import java.net.DatagramSocket
import java.net.Inet4Address
import java.net.InetAddress
import java.net.InetSocketAddress
import kotlin.math.max
import kotlin.math.roundToInt

class HaptipadNativeModule : Module() {
  private val context: Context
    get() = appContext.reactContext?.applicationContext ?: throw IllegalStateException("React context is not available")

  // ---------------------------------------------------------------- UDP
  @Volatile private var socket: DatagramSocket? = null
  @Volatile private var target: InetSocketAddress? = null

  @Synchronized
  private fun openSocket(): Int {
    socket?.let { if (!it.isClosed) return it.localPort }
    val s = DatagramSocket(null)
    s.reuseAddress = true
    s.bind(InetSocketAddress(0))
    socket = s
    val receiver = Thread({
      val buf = ByteArray(2048)
      while (!s.isClosed) {
        try {
          val packet = DatagramPacket(buf, buf.size)
          s.receive(packet)
          // only the Mac we talk to: like a connected socket, and what NWConnection does on iOS
          val t = target
          if (t == null || packet.socketAddress != t) continue
          val bytes = ArrayList<Int>(packet.length)
          for (i in 0 until packet.length) bytes.add(buf[packet.offset + i].toInt() and 0xFF)
          sendEvent("onMessage", mapOf("bytes" to bytes))
        } catch (e: Exception) {
          if (s.isClosed) break
        }
      }
    }, "haptipad-udp")
    receiver.isDaemon = true
    receiver.start()
    return s.localPort
  }

  @Synchronized
  private fun closeSocket() {
    socket?.close()
    socket = null
  }

  // ---------------------------------------------------------------- discovery
  private val main = Handler(Looper.getMainLooper())
  private val secureRandom = java.security.SecureRandom()
  private var nsd: NsdManager? = null
  private var discoveryListener: NsdManager.DiscoveryListener? = null
  private val services = LinkedHashMap<String, Map<String, Any>>()
  private val pending = ArrayDeque<NsdServiceInfo>()
  private var resolving = false

  private fun startDiscovery(type: String) {
    stopDiscovery()
    val manager = context.getSystemService(Context.NSD_SERVICE) as? NsdManager ?: return
    nsd = manager
    val listener = object : NsdManager.DiscoveryListener {
      override fun onStartDiscoveryFailed(serviceType: String, errorCode: Int) {
        sendEvent("onDiscoveryError", mapOf("message" to "NSD start failed ($errorCode)"))
      }
      override fun onStopDiscoveryFailed(serviceType: String, errorCode: Int) {}
      override fun onDiscoveryStarted(serviceType: String) {}
      override fun onDiscoveryStopped(serviceType: String) {}
      override fun onServiceFound(info: NsdServiceInfo) {
        main.post { pending.addLast(info); resolveNext() }
      }
      override fun onServiceLost(info: NsdServiceInfo) {
        main.post {
          if (services.remove(info.serviceName) != null) emitServices()
        }
      }
    }
    discoveryListener = listener
    try {
      manager.discoverServices(type, NsdManager.PROTOCOL_DNS_SD, listener)
    } catch (e: Exception) {
      discoveryListener = null
      sendEvent("onDiscoveryError", mapOf("message" to (e.message ?: "NSD failed")))
    }
  }

  private fun stopDiscovery() {
    val manager = nsd
    val listener = discoveryListener
    if (manager != null && listener != null) {
      try {
        manager.stopServiceDiscovery(listener)
      } catch (_: Exception) {
      }
    }
    discoveryListener = null
    pending.clear()
    resolving = false
    services.clear()
  }

  @Suppress("DEPRECATION")
  private fun resolveNext() {
    if (resolving) return
    val manager = nsd ?: return
    val info = pending.removeFirstOrNull() ?: return
    resolving = true
    try {
      manager.resolveService(info, object : NsdManager.ResolveListener {
        override fun onResolveFailed(serviceInfo: NsdServiceInfo, errorCode: Int) {
          main.post {
            resolving = false
            resolveNext()
          }
        }

        override fun onServiceResolved(serviceInfo: NsdServiceInfo) {
          main.post {
            val host = hostOf(serviceInfo)
            if (host != null && discoveryListener != null) {
              services[serviceInfo.serviceName] =
                mapOf("name" to serviceInfo.serviceName, "host" to host, "port" to serviceInfo.port)
              emitServices()
            }
            resolving = false
            resolveNext()
          }
        }
      })
    } catch (e: Exception) {
      resolving = false
    }
  }

  @Suppress("DEPRECATION")
  private fun hostOf(info: NsdServiceInfo): String? {
    if (Build.VERSION.SDK_INT >= 34) {
      val addresses = info.hostAddresses
      val best = addresses.firstOrNull { it is Inet4Address } ?: addresses.firstOrNull()
      if (best != null) return best.hostAddress
    }
    return info.host?.hostAddress
  }

  private fun emitServices() {
    sendEvent("onServices", mapOf("services" to services.values.toList()))
  }

  // ---------------------------------------------------------------- haptics
  private val hapticThread = HandlerThread("haptipad-haptics").apply { start() }
  private val haptic = Handler(hapticThread.looper)
  private var rumbleAmp = 0
  private val rumbleTimeout = Runnable { cancelRumble() }

  private val vibrator: Vibrator? by lazy {
    if (Build.VERSION.SDK_INT >= 31) {
      (context.getSystemService(Context.VIBRATOR_MANAGER_SERVICE) as? VibratorManager)?.defaultVibrator
    } else {
      @Suppress("DEPRECATION")
      context.getSystemService(Context.VIBRATOR_SERVICE) as? Vibrator
    }
  }

  private fun vibrate(effect: VibrationEffect) {
    val v = vibrator ?: return
    try {
      if (Build.VERSION.SDK_INT >= 33) {
        // MEDIA, not TOUCH: the system "touch feedback" switch must not silence a game controller
        v.vibrate(effect, VibrationAttributes.createForUsage(VibrationAttributes.USAGE_MEDIA))
      } else {
        @Suppress("DEPRECATION")
        v.vibrate(
          effect,
          AudioAttributes.Builder()
            .setUsage(AudioAttributes.USAGE_GAME)
            .setContentType(AudioAttributes.CONTENT_TYPE_SONIFICATION)
            .build()
        )
      }
    } catch (_: Exception) {
    }
  }

  private fun primitivesSupported(ids: IntArray): Boolean {
    val v = vibrator ?: return false
    return Build.VERSION.SDK_INT >= 30 && v.areAllPrimitivesSupported(*ids)
  }

  /** (primitive, scale, delay ms) → a composed effect, or null when the device lacks a primitive. */
  private fun compose(vararg parts: Triple<Int, Float, Int>): VibrationEffect? {
    if (Build.VERSION.SDK_INT < 30) return null
    if (!primitivesSupported(parts.map { it.first }.toIntArray())) return null
    val composition = VibrationEffect.startComposition()
    for ((id, scale, delay) in parts) composition.addPrimitive(id, scale.coerceIn(0f, 1f), delay)
    return composition.compose()
  }

  private fun predefined(id: Int, fallbackMs: Long, amplitude: Int): VibrationEffect =
    if (Build.VERSION.SDK_INT >= 29) VibrationEffect.createPredefined(id)
    else VibrationEffect.createOneShot(fallbackMs, amplitude)

  private fun effectFor(kind: String, i: Float): VibrationEffect? {
    val click = VibrationEffect.Composition.PRIMITIVE_CLICK
    val tick = VibrationEffect.Composition.PRIMITIVE_TICK
    val lowTick = VibrationEffect.Composition.PRIMITIVE_LOW_TICK
    val thud = VibrationEffect.Composition.PRIMITIVE_THUD
    val rise = VibrationEffect.Composition.PRIMITIVE_QUICK_RISE
    return when (kind) {
      "press" -> compose(Triple(click, 0.85f * i, 0)) ?: predefined(VibrationEffect.EFFECT_CLICK, 18, 200)
      "release" -> compose(Triple(lowTick, 0.55f * i, 0))
      "tick" -> compose(Triple(tick, 0.6f * i, 0)) ?: predefined(VibrationEffect.EFFECT_TICK, 8, 120)
      "edge" -> compose(Triple(tick, 1.0f * i, 0)) ?: predefined(VibrationEffect.EFFECT_TICK, 10, 160)
      "heavy" -> compose(Triple(thud, 1.0f * i, 0)) ?: predefined(VibrationEffect.EFFECT_HEAVY_CLICK, 30, 255)
      "success" -> compose(Triple(click, 0.6f * i, 0), Triple(click, 0.95f * i, 70))
        ?: predefined(VibrationEffect.EFFECT_DOUBLE_CLICK, 40, 200)
      "warning" -> compose(Triple(rise, 0.7f * i, 0), Triple(click, 0.8f * i, 90))
        ?: predefined(VibrationEffect.EFFECT_DOUBLE_CLICK, 40, 200)
      "error" -> compose(Triple(thud, 1.0f * i, 0), Triple(thud, 0.8f * i, 110), Triple(thud, 0.6f * i, 110))
        ?: VibrationEffect.createWaveform(longArrayOf(0, 60, 80, 60, 80, 60), intArrayOf(0, 255, 0, 200, 0, 150), -1)
      else -> null
    }
  }

  private fun play(kind: String, intensity: Float) {
    val i = intensity.coerceIn(0f, 1f)
    if (i <= 0f) return
    val effect = effectFor(kind, i) ?: return
    vibrate(effect)
    resumeRumbleSoon()
  }

  private fun trigger(level: Float, intensity: Float) {
    val l = level.coerceIn(0f, 1f)
    val i = intensity.coerceIn(0f, 1f)
    if (i <= 0f) return
    val effect = if (l >= 0.999f) {
      // the "break" of a fully pulled trigger
      compose(Triple(VibrationEffect.Composition.PRIMITIVE_CLICK, 1.0f * i, 0))
        ?: predefined(VibrationEffect.EFFECT_HEAVY_CLICK, 25, 255)
    } else {
      // resistance grows with travel, like an adaptive trigger
      compose(Triple(VibrationEffect.Composition.PRIMITIVE_TICK, (0.25f + 0.75f * l) * i, 0))
        ?: predefined(VibrationEffect.EFFECT_TICK, 8, (60 + 150 * l).roundToInt())
    }
    vibrate(effect)
    resumeRumbleSoon()
  }

  /** A one-shot effect replaces the running rumble; bring the rumble back right after it. */
  private fun resumeRumbleSoon() {
    if (rumbleAmp == 0) return
    val amp = rumbleAmp
    haptic.postDelayed({ if (rumbleAmp == amp) startRumbleWave(amp) }, 45)
  }

  private fun startRumbleWave(amp: Int) {
    vibrate(VibrationEffect.createWaveform(longArrayOf(0, 1000), intArrayOf(0, amp), 1))
  }

  private fun rumble(left: Int, right: Int) {
    val strong = left.coerceIn(0, 65535) / 65535f
    val weak = right.coerceIn(0, 65535) / 65535f
    val level = max(strong, weak * 0.8f)
    haptic.removeCallbacks(rumbleTimeout)
    if (level < 0.03f) {
      cancelRumble()
      return
    }
    haptic.postDelayed(rumbleTimeout, 1500)
    val v = vibrator ?: return
    val amp = if (v.hasAmplitudeControl()) (40 + level * 215).roundToInt().coerceIn(1, 255)
    else VibrationEffect.DEFAULT_AMPLITUDE
    if (amp == rumbleAmp) return
    rumbleAmp = amp
    startRumbleWave(amp)
  }

  private fun cancelRumble() {
    haptic.removeCallbacks(rumbleTimeout)
    if (rumbleAmp != 0) {
      rumbleAmp = 0
      vibrator?.cancel()
    }
  }

  // ---------------------------------------------------------------- definition
  override fun definition() = ModuleDefinition {
    Name("HaptipadNative")

    Events("onMessage", "onServices", "onDiscoveryError")

    Function("udpOpen") {
      return@Function openSocket()
    }

    AsyncFunction("udpSetTarget") { host: String, port: Int ->
      target = InetSocketAddress(InetAddress.getByName(host), port)
      return@AsyncFunction true
    }

    Function("udpSend") { data: ByteArray ->
      val s = socket ?: return@Function false
      val t = target ?: return@Function false
      return@Function try {
        s.send(DatagramPacket(data, data.size, t))
        true
      } catch (e: Exception) {
        false
      }
    }

    Function("udpClose") {
      closeSocket()
    }

    // the system random generator, for pairing and session keys
    Function("randomBytes") { count: Int ->
      require(count in 1..1024) { "randomBytes: 1..1024 bytes" }
      val out = ByteArray(count)
      secureRandom.nextBytes(out)
      return@Function out
    }

    Function("startDiscovery") { type: String ->
      main.post { startDiscovery(type) }
    }

    Function("stopDiscovery") {
      main.post { stopDiscovery() }
    }

    Function("hapticsInfo") {
      val v = vibrator
      val prims = Build.VERSION.SDK_INT >= 30 && v != null && v.areAllPrimitivesSupported(
        VibrationEffect.Composition.PRIMITIVE_CLICK,
        VibrationEffect.Composition.PRIMITIVE_TICK
      )
      return@Function mapOf(
        "supported" to (v?.hasVibrator() == true),
        "amplitude" to (v?.hasAmplitudeControl() == true),
        "primitives" to prims
      )
    }

    Function("hapticPlay") { kind: String, intensity: Double ->
      haptic.post { play(kind, intensity.toFloat()) }
    }

    Function("hapticTrigger") { level: Double, intensity: Double ->
      haptic.post { trigger(level.toFloat(), intensity.toFloat()) }
    }

    Function("hapticRumble") { left: Int, right: Int ->
      haptic.post { rumble(left, right) }
    }

    Function("hapticStop") {
      haptic.post { cancelRumble() }
    }

    OnActivityEntersBackground {
      haptic.post { cancelRumble() }
    }

    // the controller's touch surface: touches with their size (HaptipadTouchView.kt)
    View(HaptipadTouchView::class) {
      Events("onTouches")
    }

    OnDestroy {
      closeSocket()
      main.post { stopDiscovery() }
      haptic.post { cancelRumble() }
      hapticThread.quitSafely()
    }
  }
}
