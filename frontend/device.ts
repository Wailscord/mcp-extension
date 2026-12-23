import type { ExtensionContext, Unsubscribe } from "@wailscord/api";

export function publishDeviceSettings({ backend, device }: ExtensionContext): Unsubscribe {
  let latest = device.getSettings();
  let sending = false;
  let active = true;
  async function send() {
    sending = true;
    while (active) {
      const current = latest;
      try {
        await backend.call("device.publish", current);
      } catch (error) {
        if (active) console.error("mcp: sharing device settings", error);
      }
      if (latest === current) break;
    }
    sending = false;
  }
  const off = device.onSettingsChange((settings) => {
    latest = settings;
    if (!sending) void send();
  });
  void send();
  return () => {
    active = false;
    off();
  };
}
