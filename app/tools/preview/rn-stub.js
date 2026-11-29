module.exports = { Platform: { OS: "web", select: (o) => o.web ?? o.default }, PixelRatio: { get: () => 1 } };
