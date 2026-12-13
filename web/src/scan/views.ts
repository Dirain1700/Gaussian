import { Chart, LinearScale, LineController, LineElement, PointElement, Tooltip, Title } from "chart.js";
import { createViewer } from "3dmol";
import type { GLViewer } from "3dmol";
import type { Atom, Point, Scan, Unit } from "./api";

Chart.register(LinearScale, LineController, LineElement, PointElement, Tooltip, Title);

export function energyUnit(unit: Unit): string {
    return unit === "kj_mol" ? "kJ/mol" : "kcal/mol";
}

export function coordinateUnit(unit: Scan["coordinate_unit"]): string {
    return unit === "angstrom" ? "Å" : "°";
}

export class EnergyPlot {
    private readonly chart: Chart<"line", { x: number; y: number | null }[]>;
    private selected = 0;

    constructor(canvas: HTMLCanvasElement, select: (point: number) => void) {
        this.chart = new Chart(canvas, {
            type: "line",
            data: {
                datasets: [
                    {
                        data: [],
                        borderColor: "#216a68",
                        backgroundColor: "#216a68",
                        pointRadius: (context) => (context.dataIndex === this.selected ? 6 : 3),
                        spanGaps: false,
                    },
                ],
            },
            options: {
                animation: false,
                maintainAspectRatio: false,
                onClick: (_, [point]) => {
                    if (point) select(point.index);
                },
                scales: {
                    x: { type: "linear", title: { display: true, text: "" } },
                    y: { type: "linear", title: { display: true, text: "" } },
                },
                plugins: {
                    title: { display: true, text: "" },
                    tooltip: {
                        callbacks: {
                            title: ([point]) => (point ? `点 ${point.dataIndex}` : ""),
                            label: (point) => `${point.parsed.x?.toFixed(5)} / ${point.formattedValue}`,
                        },
                    },
                },
            },
            plugins: [
                {
                    id: "opaqueBackground",
                    beforeDraw: ({ ctx, width, height }) => {
                        ctx.save();
                        ctx.globalCompositeOperation = "destination-over";
                        ctx.fillStyle = "#f8fafb";
                        ctx.fillRect(0, 0, width, height);
                        ctx.restore();
                    },
                },
            ],
        });
    }

    draw(scan: Scan, baseline: string): void {
        const dataset = this.chart.data.datasets[0];
        const { scales, plugins } = this.chart.options;
        if (!dataset || !scales?.x?.title || !scales.y?.title || !plugins?.title) return;
        const xUnit = coordinateUnit(scan.coordinate_unit);
        const yUnit = energyUnit(scan.energy_unit);
        scales.x.title.text = `目標座標 (${xUnit})`;
        scales.y.title.text = `相対電子エネルギー (${yUnit})`;
        plugins.title.text = baseline;
        const tooltip = plugins.tooltip?.callbacks;
        if (tooltip) {
            tooltip.label = (point) => `${point.parsed.x?.toFixed(5)} ${xUnit} / ${point.formattedValue} ${yUnit}`;
        }
        dataset.data = scan.points.map((p) => ({ x: p.target, y: p.relative_energy }));
        this.chart.update();
    }

    select(point: Point): void {
        this.selected = point.index;
        this.chart.update();
    }

    png(): string {
        return this.chart.toBase64Image();
    }

    destroy(): void {
        this.chart.destroy();
    }
}

export class MoleculeView {
    private viewer: GLViewer | undefined;
    private first = true;

    constructor(private readonly host: HTMLElement) {}

    draw(atoms: Atom[]): void {
        try {
            this.viewer ??= createViewer(this.host, { backgroundColor: "#f8fafb", disableFog: true });
            if (!this.viewer) throw new Error("WebGL unavailable");
            const viewer = this.viewer;
            viewer.removeAllLabels();
            viewer.removeAllModels();
            const body = atoms.map((atom) => `${atom.element} ${atom.xyz.join(" ")}`).join("\n");
            viewer.addModel(`${atoms.length}\nScan\n${body}\n`, "xyz");
            viewer.setStyle({}, { stick: { radius: 0.12 }, sphere: { scale: 0.28 } });
            atoms.forEach((atom, i) => {
                const [x, y, z] = atom.xyz;
                if (x === undefined || y === undefined || z === undefined) return;
                viewer.addLabel(String(i + 1), { position: { x, y, z }, fontSize: 11, inFront: true });
            });
            if (this.first) viewer.zoomTo();
            this.first = false;
            viewer.render();
        } catch {
            this.host.textContent = "3D表示を利用できません。構造はXYZで取得できます。";
        }
    }

    destroy(): void {
        this.viewer?.clear();
        this.host.replaceChildren();
    }
}
