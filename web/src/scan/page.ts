import type { Unit } from "./api";
import { ScanController } from "./controller";
import { coordinateUnit, energyUnit, EnergyPlot, MoleculeView } from "./views";

class ScanPage {
    private readonly listeners = new AbortController();
    private readonly controller: ScanController;
    private readonly plot: EnergyPlot;
    private readonly molecule: MoleculeView;
    private readonly status = this.element("scan-status", HTMLElement);
    private readonly baseline = this.element("scan-baseline", HTMLElement);
    private readonly point = this.element("scan-point", HTMLElement);
    private readonly unitInput = this.element("scan-unit", HTMLSelectElement);
    private readonly referenceInput = this.element("scan-reference", HTMLSelectElement);
    private readonly manual = this.element("scan-manual", HTMLInputElement);
    private readonly manualLabel = this.element("scan-manual-label", HTMLElement);
    private readonly slider = this.element("scan-slider", HTMLInputElement);
    private readonly prev = this.element("scan-prev", HTMLButtonElement);
    private readonly next = this.element("scan-next", HTMLButtonElement);
    private readonly zero = this.element("scan-zero", HTMLButtonElement);
    private readonly png = this.element("scan-png", HTMLButtonElement);
    private readonly csv = this.element("scan-csv", HTMLAnchorElement);
    private readonly xyz = this.element("scan-xyz", HTMLAnchorElement);
    private timer: number | undefined;
    private refreshGeneration = 0;

    constructor(job: string) {
        this.controller = new ScanController(job);
        this.plot = new EnergyPlot(this.element("scan-chart", HTMLCanvasElement), (index) => this.select(index));
        this.molecule = new MoleculeView(this.element("scan-molecule", HTMLElement));
        let unit: Unit = "kj_mol";
        try {
            if (localStorage.getItem("scan-energy-unit") === "kcal_mol") unit = "kcal_mol";
        } catch {
            // Storage may be disabled; the controls still work.
        }
        this.controller.setUnit(unit);
        this.unitInput.value = unit;
        const options = { signal: this.listeners.signal };
        this.unitInput.addEventListener(
            "change",
            () => {
                const unit = this.unitInput.value === "kcal_mol" ? "kcal_mol" : "kj_mol";
                this.controller.setUnit(unit);
                try {
                    localStorage.setItem("scan-energy-unit", unit);
                } catch {
                    // Retain the selection for this page even when storage is disabled.
                }
                void this.refresh();
            },
            options
        );
        this.referenceInput.addEventListener("change", () => this.setReference(), options);
        this.manual.addEventListener("change", () => this.setReference(), options);
        this.zero.addEventListener(
            "click",
            () => {
                this.controller.setReference({ mode: "point", index: this.controller.selected });
                this.referenceInput.value = "point";
                this.manualLabel.hidden = true;
                void this.refresh();
            },
            options
        );
        this.slider.addEventListener("input", () => this.select(this.slider.valueAsNumber), options);
        this.prev.addEventListener("click", () => this.select(this.controller.selected - 1), options);
        this.next.addEventListener("click", () => this.select(this.controller.selected + 1), options);
        this.png.addEventListener(
            "click",
            () => {
                const link = document.createElement("a");
                link.href = this.plot.png();
                link.download = "scan.png";
                link.click();
            },
            options
        );
        window.addEventListener(
            "pagehide",
            (event) => {
                if (!event.persisted) this.destroy();
            },
            options
        );
        void this.refresh();
    }

    private element<T extends HTMLElement>(id: string, type: { new (): T }): T {
        const el = document.getElementById(id);
        if (!(el instanceof type)) throw new Error(`Missing control: ${id}`);
        return el;
    }

    private setReference(): void {
        const mode = this.referenceInput.value;
        this.manualLabel.hidden = mode !== "manual";
        if (mode === "manual") {
            const eh = this.manual.valueAsNumber;
            if (!Number.isFinite(eh)) {
                this.manual.focus();
                return;
            }
            this.controller.setReference({ mode, eh });
        } else if (mode === "first" || mode === "minimum") {
            this.controller.setReference({ mode });
        }
        void this.refresh();
    }

    private async refresh(): Promise<void> {
        window.clearTimeout(this.timer);
        const generation = ++this.refreshGeneration;
        let continuePolling = true;
        try {
            const hadPoints = Boolean(this.controller.data?.points.length);
            const scan = await this.controller.refresh();
            if (!scan || generation !== this.refreshGeneration) return;
            continuePolling = scan.state === "queued" || scan.state === "running" || scan.state === "cancelling";
            const state = {
                queued: "待機中",
                running: "計算中",
                cancelling: "中止処理中",
                cancelled: "中止済み",
                succeeded: "完了",
                failed: "失敗",
                interrupted: "中断",
            }[scan.state];
            this.status.textContent = `${state}：${scan.points.length} / ${scan.total} 点が収束`;
            const referenceName = {
                minimum: "最小エネルギー",
                first: "先頭の収束点",
                point: "指定点",
                manual: "手入力",
            }[this.controller.referenceMode];
            const point = scan.reference_point_index === null ? "" : `・点 ${scan.reference_point_index}`;
            const baseline =
                scan.reference_energy_eh === null
                    ? "ゼロ基準：未確定"
                    : `${referenceName}${point} = ${scan.reference_energy_eh.toFixed(10)} Hartree`;
            this.baseline.textContent = baseline;
            this.plot.draw(scan, baseline);
            this.csv.href = this.controller.csv();
            this.png.disabled = scan.points.length === 0;
            this.slider.disabled = scan.points.length === 0;
            this.slider.max = String(Math.max(0, scan.points.length - 1));
            this.zero.disabled = scan.points.length === 0;
            if (!hadPoints && scan.points.length > 0) this.select(0);
            else this.describePoint();
        } catch (error) {
            if (generation === this.refreshGeneration)
                this.status.textContent = error instanceof Error ? error.message : "結果を取得できません";
        } finally {
            if (generation === this.refreshGeneration && continuePolling) {
                this.timer = window.setTimeout(() => void this.refresh(), document.hidden ? 30000 : 5000);
            }
        }
    }

    private select(index: number): void {
        const point = this.controller.select(index);
        if (!point) return;
        this.plot.select(point);
        this.describePoint();
        this.xyz.hidden = false;
        this.xyz.href = this.controller.xyz();
        void this.loadStructure();
    }

    private async loadStructure(): Promise<void> {
        try {
            const atoms = await this.controller.structure();
            if (atoms) this.molecule.draw(atoms);
        } catch {
            this.point.textContent += "（構造の取得に失敗しました）";
        }
    }

    private describePoint(): void {
        const scan = this.controller.data;
        const selected = this.controller.selected;
        const p = scan?.points[selected];
        this.prev.disabled = !p || selected === 0;
        this.next.disabled = !scan?.points[selected + 1];
        if (!scan || !p) return;
        this.slider.value = String(p.index);
        const unit = coordinateUnit(scan.coordinate_unit);
        const relative =
            p.relative_energy === null ? "—" : `${p.relative_energy.toFixed(4)} ${energyUnit(scan.energy_unit)}`;
        this.point.textContent = `点 ${p.index}（収束） · 目標 ${p.target.toFixed(6)} / 実値 ${p.actual.toFixed(6)} ${unit} · ${p.energy_eh.toFixed(10)} Hartree · 相対 ${relative}`;
    }

    private destroy(): void {
        window.clearTimeout(this.timer);
        this.refreshGeneration++;
        this.listeners.abort();
        this.controller.destroy();
        this.plot.destroy();
        this.molecule.destroy();
    }
}

function start(): void {
    const job = document.getElementById("scan")?.dataset.jobId;
    if (job) new ScanPage(job);
}

start();
