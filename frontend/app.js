const eventLabels = {
  temperature: "温度超标",
  delay: "配送延误",
  package_damage: "包装破损",
  shortage: "缺货少件",
};

const statusLabels = {
  pending: "待处理",
  approved: "已通过",
  rejected: "已驳回",
  more_info: "补充资料",
};

const state = {
  claims: [],
};

const claimForm = document.querySelector("#claimForm");
const formMessage = document.querySelector("#formMessage");
const claimList = document.querySelector("#claimList");
const statusFilter = document.querySelector("#statusFilter");
const eventFilter = document.querySelector("#eventFilter");
const template = document.querySelector("#claimTemplate");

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

  setMessage("正在提交...", "");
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
    setMessage("赔付申请已创建。", "success");
    await loadClaims();
  } catch (error) {
    setMessage(error.message, "error");
  }
});

statusFilter.addEventListener("change", loadClaims);
eventFilter.addEventListener("change", loadClaims);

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
    renderSummary();
  } catch (error) {
    claimList.innerHTML = `<div class="empty">${escapeHTML(error.message)}</div>`;
  }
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
    node.querySelector("h3").textContent = `${claim.shipmentNo} · ${claim.storeName}`;
    node.querySelector(".meta").textContent = `${eventLabels[claim.eventType]} · ${claim.contactName} · ${formatTime(claim.createdAt)}`;
    node.querySelector(".amount-block strong").textContent = formatMoney(claim.requestedAmount);
    node.querySelector(".description").textContent = claim.description;

    const status = node.querySelector(".status-pill");
    status.textContent = statusLabels[claim.status];
    status.classList.add(`status-${claim.status}`);

    const details = node.querySelector(".details");
    details.append(
      detailItem("到货温度", `${claim.temperatureCelsius.toFixed(1)} C`),
      detailItem("处理状态", statusLabels[claim.status]),
      detailItem("赔付金额", formatMoney(claim.approvedAmount)),
      detailItem("处理说明", claim.handlerNote || "未处理")
    );

    const resolveForm = node.querySelector(".resolve-form");
    if (claim.status !== "pending") {
      resolveForm.hidden = true;
    } else {
      resolveForm.addEventListener("submit", (event) => resolveClaim(event, claim.id));
      resolveForm.elements.status.addEventListener("change", () => syncApprovedAmount(resolveForm));
      syncApprovedAmount(resolveForm);
    }

    claimList.append(node);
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
    setMessage("处理结果已保存。", "success");
    await loadClaims();
  } catch (error) {
    setMessage(error.message, "error");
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

function renderSummary() {
  const allClaims = state.claims;
  const pending = allClaims.filter((claim) => claim.status === "pending").length;
  const approvedAmount = allClaims.reduce((sum, claim) => sum + claim.approvedAmount, 0);
  document.querySelector("#totalCount").textContent = String(allClaims.length);
  document.querySelector("#pendingCount").textContent = String(pending);
  document.querySelector("#approvedAmount").textContent = formatMoney(approvedAmount);
}

function detailItem(label, value) {
  const item = document.createElement("span");
  const title = document.createElement("strong");
  title.textContent = label;
  item.append(title, document.createTextNode(value));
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
    month: "2-digit",
    day: "2-digit",
    hour: "2-digit",
    minute: "2-digit",
  }).format(date);
}

function setMessage(text, type) {
  formMessage.textContent = text;
  formMessage.className = `message ${type || ""}`.trim();
}

function escapeHTML(value) {
  return value.replace(/[&<>"']/g, (char) => {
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

loadClaims();
