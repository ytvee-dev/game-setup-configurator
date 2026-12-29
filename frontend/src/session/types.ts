type HistoryValue =
  | null
  | boolean
  | number
  | string
  | readonly HistoryValue[]
  | { readonly [key: string]: HistoryValue };

export interface Needs {
  readonly goal: string | null;
  readonly budgetKzt: number | null;
  readonly games: readonly string[];
  readonly resolution: string | null;
  readonly targetFps: number | null;
  readonly wifi: { readonly minimum: string | null; readonly integratedOnly: boolean } | null;
  readonly usb: readonly {
    readonly connector: string;
    readonly minimumMbps: number;
    readonly location: string;
    readonly count: number;
    readonly free: boolean;
  }[];
  readonly peripherals: readonly string[];
  readonly notes: string | null;
}

export interface Line {
  readonly lineId: string;
  readonly sku: string;
  readonly quantity: number;
  readonly owned: boolean;
}

export interface Consultation {
  readonly sessionId: string;
  readonly revision: number;
  readonly catalogVersion: string | null;
  readonly cityId: string | null;
  readonly needs: Needs;
  readonly lines: readonly Line[];
  readonly history: HistoryValue;
}

export interface Context extends Pick<Consultation, "sessionId" | "revision" | "cityId" | "needs" | "lines"> {
  readonly requestId: string;
  readonly catalogVersion?: string;
}

export interface ResponseContext extends Pick<Context, "requestId" | "sessionId" | "revision"> {
  readonly catalogVersion: string;
}

export interface BuildSelection extends Pick<Consultation, "cityId" | "needs" | "lines"> {
  readonly revision: number;
  readonly catalogVersion: string;
}

export type RequestKind = "change" | "restore" | "read";

export interface SessionSnapshot {
  readonly consultation: Consultation;
  readonly storage: "persistent" | "temporary";
}
