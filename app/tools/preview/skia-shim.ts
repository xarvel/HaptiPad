// "@shopify/react-native-skia" for Node: the headless build plus a lazy Skia and a plain vec.
export * from "@shopify/react-native-skia/lib/module/headless";
import { getSkiaExports } from "@shopify/react-native-skia/lib/module/headless";
export const Skia: any = new Proxy({}, { get: (_t, k) => (getSkiaExports().Skia as any)[k] });
export const vec = (x = 0, y?: number) => ({ x, y: y ?? x });
