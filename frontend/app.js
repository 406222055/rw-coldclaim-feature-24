const eventLabels = {
  temperature: "温度超标",
  delay: "配送延误",
  package_damage: "包装破损",
  shortage: "缺货少件",
};

const statusLabels = {
  pending: "待处理",
  pending_second_review: "待二审",
  approved: "已通过",
  rejected: "已驳回",
  more_info: "补充资料",
  archived: "已归档",
};

const actionLabels = {
  create: "创建",
  resolve: "处理",
  archive: "归档",
  batch_archive: "批量归档",
  withdraw: "撤回",
  reapply: "重申",
  cancel_second_review: "取消二审",
  start_second_review: "启动二审",
};

const terminalStatuses = new Set(["approved", "rejected"]);
const pendingStatuses = new Set(["pending", "more_info"]);

function getStatusLabel(status) {
  if (statusLabels[status]) return statusLabels[status];
  return "未知状态";
}

function getStatusClass(status) {
  if (statusLabels[status]) return `status-${status}`;
  return "status-unknown";
}

const state = {
  claims: [],
};

const claimForm = document.querySelector("#claimForm");
const formMessage = document.querySelector("#formMessage");
const claimList = document.querySelector("#claimList");
const statusFilter = document.querySelector("#statusFilter");
const eventFilter = document.querySelector("#eventFilter");
const template = document.querySelector("#claimTemplate");
const batchArchiveForm = document.querySelector("#batchArchiveForm");
const batchArchiveMessage = document.querySelector("#batchArchiveMessage");

claimForm.addEventListener("submit", async (event) => {
  event.preventDefault();
  const form = new FormData(claimForm);
  const payload = {
    shipmentNo: form.get("shipmentNo"),
    storeName: form.get("storeName"),
    contactName: form.get("contactName"),
    eventType: form.get("eventType"),
    temperatureCelsius: Number(form.get("temperatureCelsius")),
    requestedAmount: Number(form.get("requestedAmount")),
    description: form.get("description"),
  };

  setFormMessage("正在提交...", "");
  try {
    const response = await fetch("/api/claims", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(payload),
    });
    const result = await response.json();
    if (!response.ok) {
      throw new Error(result.error || "提交失败");
    }
    claimForm.reset();
    claimForm.elements.temperatureCelsius.value = "8.5";
    setFormMessage("赔付申请已创建。", "success");
    await refreshAll();
  } catch (error) {
    setFormMessage(error.message, "error");
  }
});

batchArchiveForm.addEventListener("submit", async (event) => {
  event.preventDefault();
  const form = new FormData(batchArchiveForm);
  const payload = {
    idleDays: Number(form.get("idleDays")),
    archiveNote: form.get("archiveNote") || "",
  };
  if (!payload.idleDays || payload.idleDays <= 0) {
    setBatchArchiveMessage("无操作天数必须大于 0", "error");
    return;
  }

  setBatchArchiveMessage("正在执行批量归档...", "");
  try {
    const response = await fetch("/api/claims/batch-archive", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(payload),
    });
    const result = await response.json();
    if (!response.ok) {
      throw new Error(result.error || "批量归档失败");
    }
    let msg;
    let level = "success";
    if (result.message) {
      msg = result.message;
    } else {
      msg = `批量归档完成，共归档 ${result.archivedCount} 条申请。`;
      if (result.skippedIds && result.skippedIds.length > 0) {
        msg += ` 跳过 ${result.skippedIds.length} 条（日期解析失败）。`;
      }
    }
    if (result.secondReviewIds && result.secondReviewIds.length > 0) {
      level = "warning";
    }
    setBatchArchiveMessage(msg, level);
    await refreshAll();
  } catch (error) {
    setBatchArchiveMessage(error.message, "error");
  }
});

statusFilter.addEventListener("change", loadClaims);
eventFilter.addEventListener("change", loadClaims);

async function refreshAll() {
  await Promise.all([loadClaims(), loadStats()]);
}

async function loadClaims() {
  const query = new URLSearchParams();
  if (statusFilter.value) query.set("status", statusFilter.value);
  if (eventFilter.value) query.set("eventType", eventFilter.value);

  try {
    const response = await fetch(`/api/claims?${query.toString()}`);
    const result = await response.json();
    if (!response.ok) {
      throw new Error(result.error || "读取失败");
    }
    state.claims = result;
    renderClaims();
  } catch (error) {
    claimList.innerHTML = `<div class="empty">${escapeHTML(error.message)}</div>`;
  }
}

async function loadStats() {
  try {
    const response = await fetch("/api/stats");
    const result = await response.json();
    if (response.ok && result) {
      document.querySelector("#totalCount").textContent = String(result.totalCount || 0);
      document.querySelector("#pendingCount").textContent = String(result.pendingCount || 0);
      document.querySelector("#approvedAmount").textContent = formatMoney(result.approvedAmount || 0);
      document.querySelector("#archivedCount").textContent = String(result.archivedCount || 0);
      return;
    }
  } catch (_) {}
  const activeClaims = state.claims.filter((c) => c.status !== "archived");
  const pending = activeClaims.filter(
    (c) => c.status === "pending" || c.status === "more_info" || c.status === "pending_second_review"
  ).length;
  const approvedAmount = activeClaims
    .filter((c) => c.status === "approved")
    .reduce((sum, c) => sum + (c.approvedAmount || 0), 0);
  document.querySelector("#totalCount").textContent = String(activeClaims.length);
  document.querySelector("#pendingCount").textContent = String(pending);
  document.querySelector("#approvedAmount").textContent = formatMoney(approvedAmount);
  document.querySelector("#archivedCount").textContent = String(
    state.claims.filter((c) => c.status === "archived").length
  );
}

function renderClaims() {
  claimList.replaceChildren();
  if (state.claims.length === 0) {
    const empty = document.createElement("div");
    empty.className = "empty";
    empty.textContent = "暂无符合条件的赔付申请";
    claimList.append(empty);
    return;
  }

  state.claims.forEach((claim) => {
    const node = template.content.firstElementChild.cloneNode(true);
    node.dataset.claimId = claim.id;

    node.querySelector("h3").textContent = `${claim.shipmentNo} · ${claim.storeName}`;
    node.querySelector(".meta").textContent = `${eventLabels[claim.eventType] || claim.eventType} · ${
      claim.contactName
    } · ${formatTime(claim.createdAt)}`;
    node.querySelector(".amount-block strong").textContent = formatMoney(claim.requestedAmount);
    node.querySelector(".description").textContent = claim.description;

    const statusPill = node.querySelector(".status-pill");
    statusPill.textContent = getStatusLabel(claim.status);
    statusPill.classList.add(getStatusClass(claim.status));

    const details = node.querySelector(".details");
    const detailItems = [
      detailItem("到货温度", `${claim.temperatureCelsius.toFixed(1)} C`),
      detailItem("处理状态", getStatusLabel(claim.status)),
      detailItem("赔付金额", formatMoney(claim.approvedAmount)),
      detailItem("处理说明", claim.handlerNote || "未处理"),
    ];
    if (claim.archivedAt) {
      detailItems.push(detailItem("归档时间", formatTime(claim.archivedAt)));
    }
    if (claim.archiveNote) {
      detailItems.push(detailItem("归档备注", claim.archiveNote));
    }
    details.append(...detailItems);

    const resolveForm = node.querySelector(".resolve-form");
    const archiveBtn = node.querySelector(".archive-btn");
    const isArchived = claim.status === "archived";

    if (isArchived || claim.status !== "pending") {
      resolveForm.hidden = true;
    } else {
      resolveForm.addEventListener("submit", (event) => resolveClaim(event, claim.id));
      resolveForm.elements.status.addEventListener("change", () => syncApprovedAmount(resolveForm));
      syncApprovedAmount(resolveForm);
    }

    const canArchive = terminalStatuses.has(claim.status) && !isArchived;
    const isSecondReview = claim.status === "pending_second_review";
    if (isArchived || !canArchive) {
      archiveBtn.hidden = true;
      if (isSecondReview) {
        archiveBtn.hidden = false;
        archiveBtn.disabled = true;
        archiveBtn.classList.add("disabled");
        archiveBtn.title = "申请处于待二审状态，请先取消二审后再归档";
      }
    } else {
      archiveBtn.addEventListener("click", () => archiveClaim(claim.id, node));
    }

    const logToggle = node.querySelector(".log-toggle");
    const logList = node.querySelector(".log-list");
    const logCount = node.querySelector(".log-count");
    logCount.textContent = "";
    let logsLoaded = false;
    logToggle.addEventListener("click", async () => {
      const expanded = logToggle.classList.toggle("expanded");
      logList.hidden = !expanded;
      if (expanded && !logsLoaded) {
        await loadAndRenderLogs(claim.id, logList, logCount);
        logsLoaded = true;
      }
    });

    claimList.append(node);
  });
}

async function loadAndRenderLogs(claimId, logList, logCount) {
  try {
    const response = await fetch(`/api/claims/${encodeURIComponent(claimId)}/logs`);
    const result = await response.json();
    if (!response.ok) {
      throw new Error(result.error || "读取操作记录失败");
    }
    renderLogs(logList, result);
    logCount.textContent = result && result.length ? `(${result.length})` : "(0)";
  } catch (error) {
    logList.innerHTML = `<div class="log-error">${escapeHTML(error.message)}</div>`;
  }
}

function renderLogs(container, logs) {
  container.replaceChildren();
  if (!logs || logs.length === 0) {
    const empty = document.createElement("div");
    empty.className = "log-empty";
    empty.textContent = "暂无操作记录";
    container.append(empty);
    return;
  }
  logs.forEach((log) => {
    const item = document.createElement("div");
    item.className = "log-item";

    const header = document.createElement("div");
    header.className = "log-item-header";

    const action = document.createElement("span");
    action.className = "log-action";
    action.textContent = actionLabels[log.action] || log.action;

    const time = document.createElement("span");
    time.className = "log-time";
    time.textContent = formatTime(log.createdAt);

    header.append(action, document.createTextNode(` · ${log.operator || "system"} · `), time);

    const remark = document.createElement("div");
    remark.className = "log-remark";
    remark.textContent = log.remark || "";

    item.append(header, remark);
    container.append(item);
  });
}

async function resolveClaim(event, id) {
  event.preventDefault();
  const form = event.currentTarget;
  const status = form.elements.status.value;
  const payload = {
    status,
    approvedAmount: status === "approved" ? Number(form.elements.approvedAmount.value) : 0,
    handlerNote: form.elements.handlerNote.value,
  };

  setFormMessage("正在保存处理...", "");
  try {
    const response = await fetch(`/api/claims/${encodeURIComponent(id)}`, {
      method: "PATCH",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(payload),
    });
    const result = await response.json();
    if (!response.ok) {
      throw new Error(result.error || "处理失败");
    }
    setFormMessage("处理结果已保存。", "success");
    await refreshAll();
  } catch (error) {
    setFormMessage(error.message, "error");
  }
}

async function archiveClaim(id, node) {
  const note = window.prompt("归档备注（可选）：", "");
  if (note === null) return;
  setFormMessage("正在归档...", "");
  try {
    const response = await fetch(`/api/claims/${encodeURIComponent(id)}/archive`, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: note ? JSON.stringify({ archiveNote: note }) : "{}",
    });
    const result = await response.json();
    if (!response.ok) {
      throw new Error(result.error || "归档失败");
    }
    setFormMessage("申请已归档。", "success");
    await refreshAll();
  } catch (error) {
    setFormMessage(error.message, "error");
  }
}

function syncApprovedAmount(form) {
  const approved = form.elements.status.value === "approved";
  form.elements.approvedAmount.disabled = !approved;
  form.elements.approvedAmount.required = approved;
  if (!approved) {
    form.elements.approvedAmount.value = "";
  }
}

function detailItem(label, value) {
  const item = document.createElement("span");
  const title = document.createElement("strong");
  title.textContent = label;
  item.append(title, document.createTextNode(String(value)));
  return item;
}

function formatMoney(value) {
  return new Intl.NumberFormat("zh-CN", {
    style: "currency",
    currency: "CNY",
    maximumFractionDigits: 2,
  }).format(value || 0);
}

function formatTime(value) {
  const date = new Date(value);
  if (Number.isNaN(date.getTime())) return value;
  return new Intl.DateTimeFormat("zh-CN", {
    year: "2-digit",
    month: "2-digit",
    day: "2-digit",
    hour: "2-digit",
    minute: "2-digit",
  }).format(date);
}

function setFormMessage(text, type) {
  formMessage.textContent = text;
  formMessage.className = `message ${type || ""}`.trim();
}

function setBatchArchiveMessage(text, type) {
  batchArchiveMessage.textContent = text;
  batchArchiveMessage.className = `message ${type || ""}`.trim();
}

function escapeHTML(value) {
  return String(value).replace(/[&<>"']/g, (char) => {
    const replacements = {
      "&": "&amp;",
      "<": "&lt;",
      ">": "&gt;",
      '"': "&quot;",
      "'": "&#039;",
    };
    return replacements[char];
  });
}

refreshAll();
