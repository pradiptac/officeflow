import { clsx, type ClassValue } from "clsx";
import { twMerge } from "tailwind-merge";

/** Joins class names. If two of them say something about the same thing, the last one counts. */
export const cn = (...names: ClassValue[]) => twMerge(clsx(names));
