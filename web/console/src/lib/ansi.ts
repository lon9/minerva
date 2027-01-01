// A CSI escape sequence: ESC, "[", parameters, intermediates and the final byte.
const CSI = new RegExp(`${String.fromCharCode(27)}\\[[0-?]*[ -/]*[@-~]`, "g");

/** Container output as a browser can show it: build tools colour it for a terminal. */
export function stripAnsi(text: string): string {
  return text.replace(CSI, "");
}
