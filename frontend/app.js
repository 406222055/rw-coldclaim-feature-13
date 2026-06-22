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

const moreInfoSubLabels = {
  waiting_reply: "等待回复",
  replied: "已回复",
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
    node.dataset.claimId = claim.id;
    node.dataset.version = String(claim.version || 1);

    node.querySelector("h3").textContent = `${claim.shipmentNo} · ${claim.storeName}`;
    node.querySelector(".meta").textContent = `${eventLabels[claim.eventType]} · ${claim.contactName} · ${formatTime(claim.createdAt)}`;
    node.querySelector(".amount-block strong").textContent = formatMoney(claim.requestedAmount);
    node.querySelector(".description").textContent = claim.description;

    const status = node.querySelector(".status-pill");
    status.textContent = buildStatusText(claim);
    status.classList.add(`status-${claim.status}`);
    if (claim.isOverdue && claim.moreInfoSubStatus === "waiting_reply") {
      status.classList.add("status-overdue");
    }

    const details = node.querySelector(".details");
    const detailItems = [
      detailItem("到货温度", `${claim.temperatureCelsius.toFixed(1)} C`),
      detailItem("处理状态", buildStatusText(claim)),
      detailItem("赔付金额", formatMoney(claim.approvedAmount)),
    ];
    if (claim.status === "more_info" || claim.moreInfoSubStatus) {
      if (claim.moreInfoDeadline && claim.moreInfoSubStatus === "waiting_reply") {
        detailItems.push(detailItem("回复截止", formatDeadline(claim.moreInfoDeadline, claim.isOverdue)));
      }
      if (claim.totalMessages) {
        detailItems.push(detailItem("对话轮次", `${claim.repliedCount || 0} 次回复 / 共 ${claim.totalMessages} 条`));
      }
      if (claim.latestSupplementMsg) {
        detailItems.push(detailItem("最新消息", truncateText(claim.latestSupplementMsg, 60)));
      }
    } else {
      detailItems.push(detailItem("处理说明", claim.handlerNote || "未处理"));
    }
    details.append(...detailItems);

    const supplementSection = node.querySelector(".supplement-section");
    const supplementMessages = node.querySelector(".supplement-messages");
    const supplementMeta = node.querySelector(".supplement-meta");
    const hasSupplement = claim.totalMessages && claim.totalMessages > 0;
    if (hasSupplement) {
      supplementSection.hidden = false;
      supplementMeta.textContent = `共 ${claim.totalMessages} 条消息`;
      renderSupplementMessages(supplementMessages, claim.id);
    }

    const replyForm = node.querySelector(".reply-form");
    const replyBtn = replyForm.querySelector(".reply-btn");
    const replyHint = replyForm.querySelector(".reply-hint");
    const canReply = claim.status === "more_info" && claim.moreInfoSubStatus === "waiting_reply";
    if (canReply) {
      replyForm.hidden = false;
      if (claim.isOverdue) {
        replyBtn.disabled = true;
        replyHint.textContent = "⚠ 已超期，无法回复，等待处理人处理";
        replyHint.classList.add("overdue-hint");
      } else if (claim.moreInfoDeadline) {
        replyHint.textContent = `请在 ${formatDeadline(claim.moreInfoDeadline, false)} 前完成回复`;
      }
      replyForm.addEventListener("submit", (event) => submitReply(event, claim.id, claim.version));
    }

    const resolveForm = node.querySelector(".resolve-form");
    const saveBtn = resolveForm.querySelector(".save-btn");
    const forceRejectBtn = resolveForm.querySelector(".force-reject-btn");
    const supplementOptions = resolveForm.querySelector(".supplement-options");
    const handlerNoteInput = resolveForm.elements.handlerNote;
    const handlerNoteLabel = resolveForm.querySelector('[name="handlerNoteLabel"]');
    const statusSelect = resolveForm.elements.status;
    const approvedAmountInput = resolveForm.elements.approvedAmount;
    const daysInput = resolveForm.elements.days;

    const canResolve = claim.status === "pending" || (claim.status === "more_info" && claim.moreInfoSubStatus === "replied");
    if (!canResolve) {
      saveBtn.disabled = true;
      if (claim.status === "approved" || claim.status === "rejected") {
        resolveForm.hidden = true;
      }
    }

    const isMoreInfoWaiting = claim.status === "more_info" && claim.moreInfoSubStatus === "waiting_reply";
    if (isMoreInfoWaiting) {
      resolveForm.hidden = false;
      saveBtn.disabled = true;
      statusSelect.disabled = true;
      approvedAmountInput.disabled = true;
      handlerNoteInput.disabled = true;
      handlerNoteInput.value = claim.handlerNote || "";
      approvedAmountInput.value = "";
      if (claim.isOverdue) {
        forceRejectBtn.hidden = false;
        forceRejectBtn.addEventListener("click", () => forceReject(claim.id, claim.version));
      }
    }

    statusSelect.addEventListener("change", () => {
      syncApprovedAmount(resolveForm);
      if (statusSelect.value === "more_info") {
        supplementOptions.hidden = false;
        handlerNoteLabel.textContent = "补充问题（必填，将展示给申请人）";
        handlerNoteInput.maxLength = 500;
        handlerNoteInput.placeholder = "请详细描述需要申请人补充的材料或说明...";
      } else {
        supplementOptions.hidden = true;
        handlerNoteLabel.textContent = "处理说明";
        handlerNoteInput.maxLength = 300;
        handlerNoteInput.placeholder = "处理说明";
      }
    });
    if (statusSelect.value === "more_info") {
      supplementOptions.hidden = false;
    }
    syncApprovedAmount(resolveForm);

    resolveForm.addEventListener("submit", (event) => resolveClaim(event, claim.id, claim.version, Number(daysInput.value)));

    claimList.append(node);
  });
}

function buildStatusText(claim) {
  if (claim.status === "more_info") {
    const sub = claim.moreInfoSubStatus;
    const subLabel = sub ? moreInfoSubLabels[sub] : "";
    const overdue = claim.isOverdue ? "（已超期）" : "";
    return `${statusLabels[claim.status]} · ${subLabel || "待补充"}${overdue}`;
  }
  if (claim.moreInfoSubStatus) {
    const subLabel = moreInfoSubLabels[claim.moreInfoSubStatus] || "";
    return `${statusLabels[claim.status]} · ${subLabel}`;
  }
  return statusLabels[claim.status];
}

function renderSupplementMessages(container, claimId) {
  const claim = state.claims.find((c) => c.id === claimId);
  if (!claim) return;
  fetch(`/api/claims/${encodeURIComponent(claimId)}`)
    .then((r) => (r.ok ? r.json() : null))
    .then((detail) => {
      const messages = (detail && detail.supplementMessages) || [];
      if (messages.length === 0) return;
      container.replaceChildren();
      messages.forEach((msg, idx) => {
        const wrap = document.createElement("div");
        wrap.className = `msg msg-${msg.role}`;
        const header = document.createElement("div");
        header.className = "msg-head";
        const role = document.createElement("strong");
        role.textContent = msg.role === "handler" ? `处理人（第 ${Math.floor(idx / 2) + 1} 轮提问）` : `申请人（第 ${Math.floor(idx / 2) + 1} 轮回复）`;
        const time = document.createElement("span");
        time.textContent = formatTime(msg.createdAt);
        header.append(role, time);
        const body = document.createElement("div");
        body.className = "msg-body";
        body.textContent = msg.content;
        wrap.append(header, body);
        container.append(wrap);
      });
    })
    .catch(() => {});
}

async function submitReply(event, id, version) {
  event.preventDefault();
  const form = event.currentTarget;
  const btn = form.querySelector(".reply-btn");
  btn.disabled = true;
  const payload = {
    reply: form.elements.reply.value,
    version: Number(version),
  };
  try {
    const response = await fetch(`/api/claims/${encodeURIComponent(id)}/supplement-reply`, {
      method: "PATCH",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(payload),
    });
    const result = await response.json();
    if (!response.ok) {
      throw new Error(result.error || "提交回复失败");
    }
    setMessage("补充回复已提交，申请重新进入待处理队列。", "success");
    await loadClaims();
  } catch (error) {
    setMessage(error.message, "error");
    btn.disabled = false;
    if (String(error.message).includes("刷新")) {
      setTimeout(loadClaims, 1500);
    }
  }
}

async function resolveClaim(event, id, version, days) {
  event.preventDefault();
  const form = event.currentTarget;
  const status = form.elements.status.value;
  const btn = form.querySelector(".save-btn");
  btn.disabled = true;
  try {
    if (status === "more_info") {
      const payload = {
        question: form.elements.handlerNote.value,
        version: Number(version),
        days: Number(days) || 3,
      };
      const response = await fetch(`/api/claims/${encodeURIComponent(id)}/supplement-request`, {
        method: "PATCH",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify(payload),
      });
      const result = await response.json();
      if (!response.ok) {
        throw new Error(result.error || "发起补充失败");
      }
      setMessage("补充资料请求已发送，等待申请人回复。", "success");
    } else {
      const payload = {
        status,
        approvedAmount: status === "approved" ? Number(form.elements.approvedAmount.value) : 0,
        handlerNote: form.elements.handlerNote.value,
        version: Number(version),
      };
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
    }
    await loadClaims();
  } catch (error) {
    setMessage(error.message, "error");
    btn.disabled = false;
    if (String(error.message).includes("刷新")) {
      setTimeout(loadClaims, 1500);
    }
  }
}

async function forceReject(id, version) {
  const reason = window.prompt("请输入强制驳回原因（必填，不超过300字）：", "申请人超期未回复补充资料");
  if (!reason || reason.trim() === "") return;
  try {
    const response = await fetch(`/api/claims/${encodeURIComponent(id)}/force-reject`, {
      method: "PATCH",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ reason: reason.trim(), version: Number(version) }),
    });
    const result = await response.json();
    if (!response.ok) {
      throw new Error(result.error || "强制驳回失败");
    }
    setMessage("已强制驳回该超期未回复的申请。", "success");
    await loadClaims();
  } catch (error) {
    setMessage(error.message, "error");
    if (String(error.message).includes("刷新")) {
      setTimeout(loadClaims, 1500);
    }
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

function formatDeadline(value, overdue) {
  const date = new Date(value);
  if (Number.isNaN(date.getTime())) return value;
  const formatted = new Intl.DateTimeFormat("zh-CN", {
    year: "numeric",
    month: "2-digit",
    day: "2-digit",
    hour: "2-digit",
    minute: "2-digit",
  }).format(date);
  const now = new Date();
  const diffMs = date - now;
  const diffHours = Math.round(diffMs / (1000 * 60 * 60));
  let tail = "";
  if (overdue) {
    tail = ` · 已超期 ${Math.abs(diffHours)} 小时`;
  } else if (diffHours >= 0 && diffHours < 72) {
    tail = ` · 剩余约 ${diffHours} 小时`;
  }
  return formatted + tail;
}

function truncateText(text, max) {
  if (!text) return "";
  return text.length > max ? text.slice(0, max) + "..." : text;
}

function setMessage(text, type) {
  formMessage.textContent = text;
  formMessage.className = `message ${type || ""}`.trim();
  if (type === "success") {
    setTimeout(() => {
      if (formMessage.className.includes("success")) {
        formMessage.textContent = "";
        formMessage.className = "message";
      }
    }, 5000);
  }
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
