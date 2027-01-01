const SECONDS_PER_MINUTE = 60;
const SECONDS_PER_HOUR = 3600;
const BYTES_PER_GIB = 1024 ** 3;

// Each base unit the server stores (metering-service-design.md 3章) and the unit people read it in.
// Both consoles show usage through this table, so a change to the metering units is made here once.
const CONVERSIONS: Record<string, { divisor: number; unit: string }> = {
  core_seconds: { divisor: SECONDS_PER_HOUR, unit: "core-hours" },
  byte_seconds: { divisor: BYTES_PER_GIB * SECONDS_PER_HOUR, unit: "GiB-hours" },
  seconds: { divisor: SECONDS_PER_MINUTE, unit: "minutes" },
};

export interface DisplayQuantity {
  value: number;
  unit: string;
}

/** Converts a base-unit decimal string; a unit without a conversion keeps its base quantity. */
export function convertQuantity(unit: string, quantity: string): DisplayQuantity {
  const conversion = CONVERSIONS[unit];
  const value = Number(quantity);
  return conversion ? { value: value / conversion.divisor, unit: conversion.unit } : { value, unit };
}
