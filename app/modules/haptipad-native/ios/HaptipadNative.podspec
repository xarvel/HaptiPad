Pod::Spec.new do |s|
  s.name           = 'HaptipadNative'
  s.version        = '0.1.0'
  s.summary        = 'HaptiPad: UDP to the bridge, Bonjour discovery, Core Haptics'
  s.license        = 'Apache-2.0'
  s.author         = 'HaptiPad'
  s.homepage       = 'https://github.com/xarvel/HaptiPad'
  s.platforms      = { :ios => '16.4' }
  s.swift_version  = '5.9'
  s.source         = { :git => 'https://github.com/xarvel/HaptiPad.git' }
  s.static_framework = true

  s.dependency 'ExpoModulesCore'
  s.frameworks = 'CoreHaptics', 'Network'

  s.pod_target_xcconfig = {
    'DEFINES_MODULE' => 'YES',
    'SWIFT_COMPILATION_MODE' => 'wholemodule'
  }

  s.source_files = '**/*.{h,m,swift}'
end
