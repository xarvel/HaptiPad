// EAS "medium" Android workers have 4 vCPUs and ~15 GB. Building the C++ of Skia, Reanimated,
// worklets and expo-modules-core all at once ran them out of memory ("Gradle build daemon
// disappeared"), so cap the parallelism here.
const { withGradleProperties } = require("expo/config-plugins");

module.exports = function withGradleLimits(config) {
  return withGradleProperties(config, (cfg) => {
    const set = (key, value) => {
      cfg.modResults = cfg.modResults.filter((p) => !(p.type === "property" && p.key === key));
      cfg.modResults.push({ type: "property", key, value });
    };
    set("org.gradle.workers.max", "2");
    set("org.gradle.parallel", "false");
    set("org.gradle.jvmargs", "-Xmx3g -XX:MaxMetaspaceSize=768m -Dfile.encoding=UTF-8");
    set("kotlin.daemon.jvmargs", "-Xmx1536m");
    return cfg;
  });
};
