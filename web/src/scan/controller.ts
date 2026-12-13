import { ScanApi } from "./api";
import type { Atom, Point, Reference, Scan, Unit } from "./api";

export class ScanController {
    private readonly api: ScanApi;
    private snapshot: Scan | undefined;
    private index = 0;
    private reference: Reference = { mode: "minimum" };
    private unit: Unit = "kj_mol";
    private scanRequest: AbortController | undefined;
    private pointRequest: AbortController | undefined;

    constructor(job: string) {
        this.api = new ScanApi(job);
    }

    get selected(): number {
        return this.index;
    }

    get data(): Scan | undefined {
        return this.snapshot;
    }

    get referenceMode(): Reference["mode"] {
        return this.reference.mode;
    }

    setUnit(unit: Unit): void {
        this.unit = unit;
    }

    setReference(reference: Reference): void {
        this.reference = reference;
    }

    select(index: number): Point | undefined {
        const point = this.snapshot?.points[index];
        if (point) this.index = index;
        return point;
    }

    async refresh(): Promise<Scan | undefined> {
        this.scanRequest?.abort();
        const request = new AbortController();
        this.scanRequest = request;
        try {
            const scan = await this.api.snapshot(this.unit, this.reference, request.signal);
            if (request.signal.aborted) return undefined;
            this.snapshot = scan;
            return scan;
        } catch (error) {
            if (!request.signal.aborted) throw error;
            return undefined;
        }
    }

    async structure(): Promise<Atom[] | undefined> {
        this.pointRequest?.abort();
        const request = new AbortController();
        this.pointRequest = request;
        try {
            const atoms = await this.api.atoms(this.index, request.signal);
            return request.signal.aborted ? undefined : atoms;
        } catch (error) {
            if (!request.signal.aborted) throw error;
            return undefined;
        }
    }

    csv(): string {
        return this.api.csv(this.unit, this.reference);
    }

    xyz(): string {
        return this.api.xyz(this.index);
    }

    destroy(): void {
        this.scanRequest?.abort();
        this.pointRequest?.abort();
    }
}
