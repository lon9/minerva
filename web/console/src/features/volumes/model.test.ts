import { describe, expect, it } from "vitest";
import { completeMounts, MAX_VOLUME_SIZE_GB, validateVolumeSize } from "./model";

describe("validateVolumeSize", () => {
  it("accepts whole GiB from 1 to the per-Volume limit", () => {
    expect(validateVolumeSize("1", 0)).toEqual({ ok: true, sizeGb: 1 });
    expect(validateVolumeSize(String(MAX_VOLUME_SIZE_GB), 0)).toEqual({ ok: true, sizeGb: MAX_VOLUME_SIZE_GB });
  });

  it.each(["", "0", "-1", "1.5", "abc", String(MAX_VOLUME_SIZE_GB + 1)])("rejects %j", (text) => {
    expect(validateVolumeSize(text, 0).ok).toBe(false);
  });

  it("refuses to shrink below the current size", () => {
    expect(validateVolumeSize("3", 5)).toEqual({ ok: false, reason: "shrink" });
    expect(validateVolumeSize("5", 5)).toEqual({ ok: true, sizeGb: 5 });
  });
});

describe("completeMounts", () => {
  it("drops rows missing a Volume or a path and trims paths", () => {
    expect(
      completeMounts([
        { volumeId: "vol-a", mountPath: " /data " },
        { volumeId: "", mountPath: "/x" },
        { volumeId: "vol-b", mountPath: "  " },
      ]),
    ).toEqual([{ volumeId: "vol-a", mountPath: "/data" }]);
  });
});
