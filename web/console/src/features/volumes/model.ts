// Per-Volume capacity limit of stage 1 (ADR-0176). The server enforces it; this only saves a round trip.
export const MAX_VOLUME_SIZE_GB = 10;
export const MAX_ENVIRONMENT_VOLUME_GB = 50;

export type VolumeSizeResult = { ok: true; sizeGb: number } | { ok: false; reason: "invalid" | "range" | "shrink" };

/** `currentGb` is 0 when creating. A Volume can only grow. */
export function validateVolumeSize(text: string, currentGb: number): VolumeSizeResult {
  const value = Number(text.trim());
  if (text.trim() === "" || !Number.isInteger(value)) return { ok: false, reason: "invalid" };
  if (value < 1 || value > MAX_VOLUME_SIZE_GB) return { ok: false, reason: "range" };
  if (value < currentGb) return { ok: false, reason: "shrink" };
  return { ok: true, sizeGb: value };
}

export interface MountValue {
  volumeId: string;
  mountPath: string;
}

/** Rows still being typed (no Volume or no path yet) are not sent. */
export const completeMounts = (mounts: readonly MountValue[]): MountValue[] =>
  mounts
    .map((mount) => ({ volumeId: mount.volumeId, mountPath: mount.mountPath.trim() }))
    .filter((mount) => mount.volumeId !== "" && mount.mountPath !== "");
