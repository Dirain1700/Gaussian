export type Unit = "kj_mol" | "kcal_mol";
export type Reference =
    { mode: "minimum" | "first" } | { mode: "point"; index: number } | { mode: "manual"; eh: number };

export interface Point {
    index: number;
    target: number;
    actual: number;
    energy_eh: number;
    relative_energy: number | null;
}

export interface Scan {
    state: "queued" | "running" | "cancelling" | "cancelled" | "succeeded" | "failed" | "interrupted";
    coordinate_unit: "angstrom" | "degree";
    energy_unit: Unit;
    reference_energy_eh: number | null;
    reference_point_index: number | null;
    total: number;
    points: Point[];
}

export interface Atom {
    element: string;
    xyz: number[];
}

function record(value: unknown): Record<string, unknown> {
    if (typeof value !== "object" || value === null || Array.isArray(value)) {
        throw new Error("データ形式が不正です");
    }
    return value as Record<string, unknown>;
}

function number(value: unknown): number {
    if (typeof value !== "number" || !Number.isFinite(value)) {
        throw new Error("数値が不正です");
    }
    return value;
}

function optionalNumber(value: unknown): number | null {
    return value === null ? null : number(value);
}

export class ScanApi {
    private readonly base: string;

    constructor(jobID: string) {
        this.base = `/api/v1/jobs/${encodeURIComponent(jobID)}`;
    }

    async snapshot(unit: Unit, reference: Reference, signal: AbortSignal): Promise<Scan> {
        const options = this.options(unit, reference);
        const json = record(await this.read(`${this.base}/points?${options}`, signal));
        const { state, coordinate_unit, energy_unit, points } = json;
        if (
            (state !== "queued" &&
                state !== "running" &&
                state !== "cancelling" &&
                state !== "cancelled" &&
                state !== "succeeded" &&
                state !== "failed" &&
                state !== "interrupted") ||
            (coordinate_unit !== "angstrom" && coordinate_unit !== "degree") ||
            energy_unit !== unit ||
            json.reference_mode !== reference.mode ||
            !Array.isArray(points)
        ) {
            throw new Error("Scanの状態または単位が不正です");
        }
        const steps = number(record(json.scan).steps);
        if (!Number.isInteger(steps) || steps < 1 || steps >= 10000 || points.length > steps + 1) {
            throw new Error("Scan点数が不正です");
        }
        return {
            state,
            coordinate_unit,
            energy_unit: unit,
            total: steps + 1,
            reference_energy_eh: optionalNumber(json.reference_energy_eh),
            reference_point_index: optionalNumber(json.reference_point_index),
            points: points.map((value: unknown, index) => {
                const p = record(value);
                if (p.index !== index) throw new Error("Scan点の順序が不正です");
                return {
                    index,
                    target: number(p.target),
                    actual: number(p.actual),
                    energy_eh: number(p.energy_eh),
                    relative_energy: optionalNumber(p.relative_energy),
                };
            }),
        };
    }

    async atoms(index: number, signal: AbortSignal): Promise<Atom[]> {
        const json = record(await this.read(`${this.base}/points/${index}/structure`, signal));
        if (json.index !== index || !Array.isArray(json.atoms) || json.atoms.length === 0) {
            throw new Error("構造データが不正です");
        }
        return json.atoms.map((value: unknown) => {
            const { element, xyz } = record(value);
            if (
                (element !== "H" && element !== "C" && element !== "Cl" && element !== "O") ||
                !Array.isArray(xyz) ||
                xyz.length !== 3
            ) {
                throw new Error("原子または座標が不正です");
            }
            return { element, xyz: xyz.map(number) };
        });
    }

    csv(unit: Unit, reference: Reference): string {
        return `${this.base}/scan.csv?${this.options(unit, reference)}`;
    }

    xyz(index: number): string {
        return `${this.base}/points/${index}/structure.xyz`;
    }

    private options(unit: Unit, reference: Reference): URLSearchParams {
        const q = new URLSearchParams({ energy_unit: unit, reference_mode: reference.mode });
        if (reference.mode === "point") q.set("reference_point_index", String(reference.index));
        if (reference.mode === "manual") q.set("reference_eh", String(reference.eh));
        return q;
    }

    private async read(url: string, signal: AbortSignal): Promise<unknown> {
        const response = await fetch(url, { signal });
        if (!response.ok) throw new Error(`結果を取得できません (HTTP ${response.status})`);
        return response.json();
    }
}
