const tauri = window.__TAURI__;
if (!tauri) {
  document.querySelector("#status").textContent =
    "La aplicación no se abrió desde el exe de Tauri: falta el puente de escritorio.";
  throw new Error("Tauri bridge unavailable");
}
const { invoke } = tauri.core;
const { open } = tauri.dialog;

const elements = {
  leftPath: document.querySelector("#left-path"),
  rightPath: document.querySelector("#right-path"),
  pickLeft: document.querySelector("#pick-left"),
  pickRight: document.querySelector("#pick-right"),
  analyze: document.querySelector("#analyze"),
  sync: document.querySelector("#sync"),
  cancel: document.querySelector("#cancel"),
  status: document.querySelector("#status"),
  summary: document.querySelector("#summary"),
  progressSection: document.querySelector("#progress-section"),
  progressLabel: document.querySelector("#progress-label"),
  progressPercent: document.querySelector("#progress-percent"),
  progressFill: document.querySelector("#progress-fill"),
  issuesSection: document.querySelector("#issues-section"),
  issues: document.querySelector("#issues"),
  rows: document.querySelector("#rows"),
  emptyFiles: document.querySelector("#empty-files"),
  filter: document.querySelector("#filter"),
};

let operations = [];
let analysis = null;

function formatBytes(bytes) {
  if (bytes === 0) return "0 B";
  const units = ["B", "KB", "MB", "GB", "TB"];
  const exponent = Math.min(Math.floor(Math.log(bytes) / Math.log(1024)), units.length - 1);
  const value = bytes / 1024 ** exponent;
  const decimals = exponent === 0 ? 0 : value < 10 ? 1 : 0;
  return `${value.toFixed(decimals)} ${units[exponent]}`;
}

function setStatus(message) {
  elements.status.textContent = message;
}

function renderVolumes(analysis) {
  for (const [prefix, volume] of [["v-left", analysis.leftVolume], ["v-right", analysis.rightVolume]]) {
    document.querySelector(`#${prefix}-fs`).textContent = volume.filesystem;
    document.querySelector(`#${prefix}-total`).textContent = formatBytes(volume.totalBytes);
    document.querySelector(`#${prefix}-used`).textContent = formatBytes(volume.usedBytes);
    document.querySelector(`#${prefix}-free`).textContent = formatBytes(volume.freeBytes);
  }
}

function renderRows() {
  const filter = elements.filter.value;
  const visible = operations.filter((operation) => filter === "all" || operation.kind === filter);
  elements.rows.replaceChildren();
  for (const operation of visible) {
    const row = document.createElement("tr");
    row.dataset.kind = operation.kind;
    const path = document.createElement("td");
    path.className = "path";
    path.textContent = operation.relativePath;
    const kind = document.createElement("td");
    kind.textContent = { new: "Copiar", replace: "Reemplazar", unchanged: "Sin cambios", conflict: "Conflicto", directory: "Carpeta", pending: "Pendiente" }[operation.kind] ?? operation.kind;
    const bytes = document.createElement("td");
    bytes.textContent = operation.bytes > 0 ? formatBytes(operation.bytes) : "—";
    row.append(path, kind, bytes);
    elements.rows.append(row);
  }
  elements.emptyFiles.hidden = visible.length > 0;
}

function renderAnalysis(result) {
  analysis = result;
  operations = result.operations;
  elements.summary.hidden = false;
  document.querySelector("#files-section").hidden = false;
  document.querySelector("#m-total").textContent = String(result.totalFiles);
  document.querySelector("#m-new").textContent = String(result.newFiles);
  document.querySelector("#m-replace").textContent = String(result.replacedFiles);
  document.querySelector("#m-bytes").textContent = formatBytes(result.transferBytes);
  renderVolumes(result);
  renderRows();
  if (result.issues.length > 0) {
    elements.issuesSection.hidden = false;
    elements.issues.replaceChildren();
    for (const issue of result.issues) {
      const item = document.createElement("li");
      item.textContent = issue;
      elements.issues.append(item);
    }
  } else {
    elements.issuesSection.hidden = true;
  }
  const canSync = result.issues.length === 0 && (result.newFiles > 0 || result.replacedFiles > 0);
  elements.sync.disabled = !canSync;
  setStatus(
    canSync
      ? `${result.newFiles + result.replacedFiles} archivo(s) pendientes de copiar.`
      : result.issues.length > 0
        ? "El análisis encontró incidencias; no se copiará nada."
        : "No hay cambios que copiar."
  );
}

async function pickFolder(target) {
  const selected = await open({ directory: true, multiple: false, title: "Elige una carpeta" });
  if (typeof selected === "string") {
    target.value = selected;
    elements.sync.disabled = true;
    setStatus("Analiza de nuevo para ver los cambios.");
  }
}

elements.pickLeft.addEventListener("click", () => pickFolder(elements.leftPath));
elements.pickRight.addEventListener("click", () => pickFolder(elements.rightPath));
elements.filter.addEventListener("change", renderRows);

elements.analyze.addEventListener("click", async () => {
  const left = elements.leftPath.value.trim();
  const right = elements.rightPath.value.trim();
  if (!left || !right) {
    setStatus("Indica las dos carpetas antes de analizar.");
    return;
  }
  elements.analyze.disabled = true;
  setStatus("Analizando… se leen y comparan los archivos.");
  try {
    const result = await invoke("analyze", { left, right });
    renderAnalysis(result);
  } catch (error) {
    setStatus(`No se pudo analizar: ${error}`);
  } finally {
    elements.analyze.disabled = false;
  }
});

tauri.event.listen("sync-progress", (event) => {
  const progress = event.payload;
  elements.progressSection.hidden = false;
  const total = progress.bytesTotal || 0;
  const percent = total > 0 ? Math.min(100, Math.round((progress.bytesDone / total) * 100)) : 0;
  elements.progressLabel.textContent = `${progress.relativePath} · ${progress.phase === "completed" ? "copiado" : progress.phase === "verifying" ? "verificando" : "copiando"}`;
  elements.progressPercent.textContent = `${percent} %`;
  elements.progressFill.style.width = `${percent}%`;
});

elements.sync.addEventListener("click", async () => {
  const left = elements.leftPath.value.trim();
  const right = elements.rightPath.value.trim();
  elements.sync.disabled = true;
  elements.cancel.disabled = false;
  elements.progressSection.hidden = false;
  elements.progressFill.style.width = "0%";
  setStatus("Copiando…");
  try {
    const result = await invoke("start_sync", { left, right });
    const copied = result.completed.length;
    const failed = result.failed.length;
    setStatus(
      failed > 0
        ? `Terminó con ${failed} error(es). Revisa las incidencias.`
        : `Se copiaron ${copied} archivo(s): ${formatBytes(result.copiedBytes)}.`
    );
    if (result.failed.length > 0) {
      elements.issuesSection.hidden = false;
      elements.issues.replaceChildren();
      for (const item of result.failed) {
        const entry = document.createElement("li");
        entry.textContent = `${item.relativePath}: ${item.error ?? "error desconocido"}`;
        elements.issues.append(entry);
      }
    }
  } catch (error) {
    setStatus(`No se pudo sincronizar: ${error}`);
  } finally {
    elements.cancel.disabled = true;
    elements.sync.disabled = false;
  }
});

elements.cancel.addEventListener("click", async () => {
  try {
    await invoke("cancel_sync");
    setStatus("Cancelando… los archivos ya copiados se conservan.");
  } catch (error) {
    setStatus(`No se pudo cancelar: ${error}`);
  }
});
