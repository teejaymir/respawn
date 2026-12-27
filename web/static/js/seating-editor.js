// Seating plan editor (Verwaltung → Locations → Sitzplan): draws the grid from
// data-plan, paints cells by clicking and dragging (or as a rectangle), writes
// text, changes the size, zooms, undoes and saves via fetch.
//
// Only loaded on the editor page (admin_seating_plan_editor.html). The
// cell types are not defined here but come from the toolbar buttons
// (data-tile-type …, generated from locations.TileTypes) – so the catalog
// exists only once, in the Go code. Only what is not floor is saved; the
// server checks everything again (locations.ParseCells). Walls connect
// automatically with their neighbors while drawing (renderCell, wallConnections).
// Seats can be divided into groups (A, B, VIP …) and numbered; the
// seat label is <group>-<number> (A-07, as in locations.SeatLabel).
// Seats can also be blocked, with a reason (orga table, emergency exit, broken chair): events that
// use the plan then block them for participants (internal/seats); the plan only stores the flag
// (cell.blocked, cell.blockNote).
(() => {
  "use strict";

  const editorElement = document.querySelector(".seating-editor");
  if (!editorElement) return;

  // ---------- Constants ----------

  // editorMessage returns a UI text from the JSON block #seating-editor-messages
  // (written by the template, so German text lives only in templates) and
  // replaces placeholders like {group} by the given values.
  const editorMessages = JSON.parse(document.getElementById("seating-editor-messages")?.textContent || "{}");
  function editorMessage(key, values = {}) {
    const template = editorMessages[key] ?? key;
    return template.replace(/\{(\w+)\}/g, (match, name) => (name in values ? String(values[name]) : match));
  }

  // The plan from the server: size, cells, groups, version and the limits.
  // The limits (grid size, groups, seat numbers) come from the Go code
  // (locations.planLimits) – so they exist only once, like the cell types.
  const initialPlan = JSON.parse(editorElement.dataset.plan);
  const MIN_GRID_SIZE = initialPlan.limits.minGridSize; // cells per direction
  const MAX_GRID_SIZE = initialPlan.limits.maxGridSize;
  const ZOOM_STEPS_PX = [8, 12, 16, 20, 24, 32]; // edge length of a cell
  const INITIAL_ZOOM_PX = 16;
  const MAX_UNDO_STEPS = 50;
  const ERASER_TILE_TYPE = "floor"; // eraser: the cell becomes floor again (no entry)
  const LABEL_TILE_TYPE = "label";
  const SEAT_TILE_TYPE = "seat";
  const ICON_SPRITE_URL = "/static/img/seating-icons.svg";
  const SVG_NAMESPACE = "http://www.w3.org/2000/svg";
  const WALL_TILE_TYPE = "wall";
  const WINDOW_TILE_TYPE = "window";
  const DOOR_TILE_TYPE = "door";

  // Seat tools (not a cell type, they only act on existing seats): group, number and block
  const ASSIGN_GROUP_TOOL = "assign-group";
  const EDIT_NUMBER_TOOL = "edit-number";
  const BLOCK_SEAT_TOOL = "block-seat";
  const UNBLOCK_SEAT_TOOL = "unblock-seat";
  const MAX_BLOCK_NOTE_LENGTH = initialPlan.limits.maxBlockNoteLength; // characters of the reason of a block
  const MAX_GROUP_COUNT = initialPlan.limits.maxGroupCount;
  const MAX_SEAT_NUMBER = initialPlan.limits.maxSeatNumber;
  // Mirrors seatGroupNamePattern in the Go code (the server checks it again)
  const SEAT_GROUP_NAME_PATTERN = /^[\p{L}\p{N}]{1,5}$/u;
  const GROUP_COLOR_COUNT = 8; // tokens --color-seating-group-1 … -8, then start again
  const NUMBERING_ROWS = "rows"; // row by row: left → right, then next row
  const NUMBERING_COLUMNS = "columns"; // column by column: top → bottom, then next column
  const NUMBERING_LABELS = { [NUMBERING_ROWS]: editorMessage("numbering_rows"), [NUMBERING_COLUMNS]: editorMessage("numbering_columns") };
  const MIN_ZOOM_PX_FOR_NUMBERS = 20; // smaller, the numbers do not fit into the cell

  // A wall connects with a line to these neighbors (and windows/doors
  // align with them). Only "wall" is stored – the shape
  // (corner, T-piece, cross …) follows from the neighbors when drawing.
  // Diagonally, only walls connect with each other (see wallConnections).
  const wallConnectingTypes = new Set(["wall", "window", "door"]);

  // Segments of the wall line from the cell center (6,6) to the respective edge or
  // corner (viewBox 0 0 12 12); without any connection a small filled square.
  // Two diagonally adjacent walls meet exactly in the shared corner –
  // so a continuous diagonal arises.
  const WALL_SEGMENT_PATHS = {
    up: "M6 6V0",
    right: "M6 6H12",
    down: "M6 6V12",
    left: "M6 6H0",
    upRight: "M6 6L12 0",
    downRight: "M6 6L12 12",
    downLeft: "M6 6L0 12",
    upLeft: "M6 6L0 0",
  };
  const LONE_WALL_PATH = "M4.5 4.5h3v3h-3z";
  // Window and door run across the full cell width or height
  const HORIZONTAL_OPENING_PATH = "M0 6H12";
  const VERTICAL_OPENING_PATH = "M6 0V12";

  // ---------- Elements ----------

  const gridElement = editorElement.querySelector(".seating-grid");
  const nameInput = editorElement.querySelector('input[name="name"]');
  const widthInput = editorElement.querySelector('input[name="width"]');
  const heightInput = editorElement.querySelector('input[name="height"]');
  const labelTextInput = editorElement.querySelector('input[name="label_text"]');
  const seatCountElement = editorElement.querySelector("[data-seat-count]");
  const ungroupedSeatCountElement = editorElement.querySelector("[data-ungrouped-seat-count]");
  const blockedSeatCountElement = editorElement.querySelector("[data-blocked-seat-count]");
  const blockNoteInput = editorElement.querySelector('input[name="block_note"]');
  const groupListElement = editorElement.querySelector("[data-group-list]");
  const addGroupButton = editorElement.querySelector('[data-editor-action="add-group"]');
  const seatToolButtons = [...editorElement.querySelectorAll("[data-tool]")];
  const undoButton = editorElement.querySelector('[data-editor-action="undo"]');
  const saveButton = editorElement.querySelector('[data-editor-action="save"]');
  const zoomOutButton = editorElement.querySelector('[data-editor-action="zoom-out"]');
  const zoomInButton = editorElement.querySelector('[data-editor-action="zoom-in"]');
  const tileTypeButtons = [...editorElement.querySelectorAll("[data-tile-type]")];
  const directionButtons = [...editorElement.querySelectorAll("[data-direction]")];
  const saveURL = editorElement.dataset.saveUrl;

  // Properties per cell type, read from the toolbar buttons:
  // code → { directionKind: "" | "arrow", hasText, hasIcon }
  const tileTypesByCode = new Map(
    tileTypeButtons.map((button) => [
      button.dataset.tileType,
      {
        directionKind: button.dataset.directionKind || "",
        hasText: button.dataset.hasText === "true",
        hasIcon: button.dataset.hasIcon === "true",
      },
    ]),
  );

  // Allowed directions per kind in the order of the buttons – the R key
  // rotates further in this order (arrow: up → right → down → left).
  const directionsByKind = {};
  for (const button of directionButtons) {
    const kind = button.dataset.directionGroup;
    (directionsByKind[kind] ||= []).push(button.dataset.direction);
  }

  // ---------- State ----------

  let gridWidth = initialPlan.width;
  // Version of the plan on the server (updated_at); sent with every save, so that
  // the server can refuse to overwrite a newer version (409 "inzwischen geändert").
  // After a successful save the response carries the new version.
  let planVersion = initialPlan.version || "";
  let gridHeight = initialPlan.height;
  // "x,y" → { x, y, type, direction?, text?, group?, number?, blocked?, blockNote? }; floor = no entry.
  // Entries are never changed, only replaced – so that the
  // snapshots for "Rückgängig" may share the same objects.
  const cellsByPosition = new Map();
  for (const cell of initialPlan.cells) cellsByPosition.set(positionKey(cell.x, cell.y), cell);

  // Seat groups { name, numbering } in the order of the editor; the
  // position determines the color. Entries are replaced, not changed.
  let seatGroups = (initialPlan.groups || []).map((seatGroup) => ({ ...seatGroup }));
  let activeGroupName = ""; // new seats go into this group; "" = no group
  // Group name ("" = no group) → number of seats; counted by writeCell
  const seatCountByGroupName = new Map();
  // Group name → highest assigned number; cache for
  // nextFreeNumber, writeCell discards it as soon as a seat leaves the group
  const highestNumberByGroupName = new Map();

  let cellElements = []; // cell elements of the grid, index y * gridWidth + x
  let activeTileType = editorElement.querySelector('[data-tile-type][aria-pressed="true"]')?.dataset.tileType || SEAT_TILE_TYPE;
  // Chosen direction per kind (only arrows now), kept when switching the cell type
  const activeDirectionByKind = { arrow: "up" };
  let activeToolMode = "paint"; // "paint" | "rectangle"
  let activeSeatTool = ""; // "" (cell type active) | ASSIGN_GROUP_TOOL | EDIT_NUMBER_TOOL | BLOCK_SEAT_TOOL | UNBLOCK_SEAT_TOOL
  let hasWarnedFullGroup = false; // "Gruppe voll" only once per paint or rectangle action

  let isPointerDown = false;
  let rectangleStart = null; // { x, y } with the rectangle tool, otherwise null
  let rectangleEnd = null;
  let selectedCellElements = []; // cells with .is-selected (preview of the rectangle)
  let changeCountAtStrokeStart = 0;

  const undoStack = []; // snapshots { width, height, cells, seatGroups, activeGroupName }, at most MAX_UNDO_STEPS
  let hasUnsavedChanges = false;
  let changeCount = 0; // counts every change – detects changes made while saving
  let seatCount = 0;
  let blockedSeatCount = 0;
  let zoomStepIndex = ZOOM_STEPS_PX.indexOf(INITIAL_ZOOM_PX);
  let isSaving = false;

  // ---------- Helper functions ----------

  // positionKey builds the key of a cell in cellsByPosition.
  function positionKey(x, y) {
    return `${x},${y}`;
  }

  // isInsideGrid reports whether a position lies within the current grid.
  function isInsideGrid(x, y) {
    return x >= 0 && x < gridWidth && y >= 0 && y < gridHeight;
  }

  // readCellPosition reads the position from a cell element (data-x, data-y).
  function readCellPosition(cellElement) {
    return { x: Number(cellElement.dataset.x), y: Number(cellElement.dataset.y) };
  }

  // findCellElement returns the cell element for an event in the grid (or null).
  function findCellElement(event) {
    const cellElement = event.target.closest(".seating-cell");
    return cellElement && gridElement.contains(cellElement) ? cellElement : null;
  }

  // showToast shows a message via the toasts from app.js (event "toast").
  function showToast(kind, message) {
    document.dispatchEvent(new CustomEvent("toast", { detail: { kind, message } }));
  }

  // isSameCell reports whether two cells (or floor twice = null) are the same –
  // then nothing has to be drawn and nothing counted as a change.
  function isSameCell(first, second) {
    if (!first || !second) return first === second;
    return (
      first.type === second.type &&
      first.direction === second.direction &&
      first.text === second.text &&
      first.group === second.group &&
      first.number === second.number &&
      first.blocked === second.blocked &&
      first.blockNote === second.blockNote
    );
  }

  // isTypingTarget reports whether an element accepts text input. There R
  // and Ctrl+Z should type or undo the text, not change the plan.
  // Radio buttons (tool, writing direction) do not count – they get the focus
  // when clicked, the keyboard shortcuts should still work afterwards.
  function isTypingTarget(element) {
    return (
      element instanceof Element &&
      (element.isContentEditable ||
        element.matches('textarea, select, input:not([type="radio"], [type="checkbox"], [type="button"], [type="submit"])'))
    );
  }

  // ---------- Groups and numbers: helper functions ----------

  // formatSeatLabel builds the seat label like locations.SeatLabel in the
  // Go code: number at least two digits ("A-07", from 100 on "A-100").
  function formatSeatLabel(groupName, number) {
    return `${groupName}-${String(number).padStart(2, "0")}`;
  }

  // seatLabel returns the label of a seat ("A-07"), without group "".
  function seatLabel(cell) {
    return cell.group ? formatSeatLabel(cell.group, cell.number) : "";
  }

  // seatTooltip returns the tooltip of a seat: its label (or "Platz ohne Gruppe") and, if the seat
  // is blocked, that and the reason.
  function seatTooltip(cell) {
    const label = seatLabel(cell) || editorMessage("seat_without_group");
    if (!cell.blocked) return label;
    return editorMessage(cell.blockNote ? "seat_blocked_with_reason" : "seat_blocked", { seat: label, reason: cell.blockNote });
  }

  // readBlockNote returns the reason from the input field for a block: whitespace and control
  // characters become single spaces, trimmed, at most MAX_BLOCK_NOTE_LENGTH characters (Array.from
  // counts Unicode characters like the server). The server refuses anything else, so this
  // makes what the user typed or pasted valid instead of failing on save.
  function readBlockNote() {
    const singleLine = blockNoteInput.value.replace(/[\p{Cc}\s]+/gu, " ").trim();
    return Array.from(singleLine).slice(0, MAX_BLOCK_NOTE_LENGTH).join("").trim();
  }

  // withBlock returns the seat blocked with the reason (a string; empty = no reason) or, with null,
  // not blocked – a new object, cells are never changed.
  function withBlock(cell, blockNote) {
    const { blocked, blockNote: previousBlockNote, ...cellWithoutBlock } = cell;
    if (blockNote === null) return cellWithoutBlock;
    return blockNote ? { ...cellWithoutBlock, blocked: true, blockNote } : { ...cellWithoutBlock, blocked: true };
  }

  // findGroupIndex returns the position of a group in seatGroups (or -1).
  function findGroupIndex(groupName) {
    return seatGroups.findIndex((seatGroup) => seatGroup.name === groupName);
  }

  // groupColorNumber returns the color number (1–8) of a group at position
  // groupIndex – after eight groups the colors repeat.
  function groupColorNumber(groupIndex) {
    return (groupIndex % GROUP_COLOR_COUNT) + 1;
  }

  // seatsOfGroup returns all seats of a group.
  function seatsOfGroup(groupName) {
    return [...cellsByPosition.values()].filter((cell) => cell.type === SEAT_TILE_TYPE && cell.group === groupName);
  }

  // isNameTaken reports whether there is another group with this name – ignoring
  // case, like the check when saving (ParseSeatGroups).
  function isNameTaken(groupName, exceptGroupName) {
    const lowerName = groupName.toLowerCase();
    return seatGroups.some((seatGroup) => seatGroup.name !== exceptGroupName && seatGroup.name.toLowerCase() === lowerName);
  }

  // nextFreeNumber returns the next number for a new seat of the group:
  // highest existing + 1 (empty group → 1). Numbers freed in between
  // stay free – numbers only change by numbering or by hand.
  // If MAX_SEAT_NUMBER is already taken, it reports "voll" (once per action) and returns null.
  function nextFreeNumber(groupName) {
    if (!highestNumberByGroupName.has(groupName)) {
      let highestNumber = 0;
      for (const cell of seatsOfGroup(groupName)) highestNumber = Math.max(highestNumber, cell.number || 0);
      highestNumberByGroupName.set(groupName, highestNumber);
    }
    const nextNumber = highestNumberByGroupName.get(groupName) + 1;
    if (nextNumber > MAX_SEAT_NUMBER) {
      if (!hasWarnedFullGroup) showToast("error", editorMessage("group_full", { group: groupName, max: MAX_SEAT_NUMBER }));
      hasWarnedFullGroup = true;
      return null;
    }
    return nextNumber;
  }

  // assignSeatToGroup returns the seat in the group groupName (cells are never
  // changed, hence a new object): "" removes group and number,
  // the same group leaves everything as it is (the number stays!), another
  // group assigns its next free number. If the group is full, the
  // seat stays unchanged.
  function assignSeatToGroup(cell, groupName) {
    if (!groupName) {
      if (!cell.group) return cell;
      const { group, number, ...cellWithoutGroup } = cell;
      return cellWithoutGroup;
    }
    if (cell.group === groupName) return cell;
    const number = nextFreeNumber(groupName);
    if (number === null) return cell;
    return { ...cell, group: groupName, number };
  }

  // numberGroup renumbers all seats of a group with 1, 2, 3 … – in
  // the order of the group: row by row (by y, then x) or column by column
  // (by x, then y). One undo step.
  function numberGroup(groupName) {
    const seatGroup = seatGroups[findGroupIndex(groupName)];
    if (!seatGroup) return;
    const isByColumns = seatGroup.numbering === NUMBERING_COLUMNS;
    const sortedSeats = seatsOfGroup(groupName).sort((first, second) =>
      isByColumns ? first.x - second.x || first.y - second.y : first.y - second.y || first.x - second.x,
    );
    runAsOneUndoStep(() => {
      sortedSeats.forEach((cell, index) => writeCell(cell.x, cell.y, { ...cell, number: index + 1 }));
    });
  }

  // ---------- Drawing ----------

  // renderGrid rebuilds all width × height cell elements – only at the start,
  // after "Größe ändern" and "Rückgängig". While painting,
  // renderCellWithNeighbors only redraws the cell and its neighbors (at 120 × 120
  // these are 14 400 elements).
  function renderGrid() {
    gridElement.style.setProperty("--seating-width", gridWidth);
    gridElement.style.setProperty("--seating-height", gridHeight);
    const fragment = document.createDocumentFragment();
    cellElements = new Array(gridWidth * gridHeight);
    for (let y = 0; y < gridHeight; y++) {
      for (let x = 0; x < gridWidth; x++) {
        const cellElement = document.createElement("div");
        cellElement.dataset.x = x;
        cellElement.dataset.y = y;
        cellElements[y * gridWidth + x] = cellElement;
        fragment.append(cellElement);
      }
    }
    selectedCellElements = [];
    gridElement.replaceChildren(fragment);
    renderAllCells();
  }

  // renderCell draws a single cell: classes seating-cell--<type> (and
  // seating-cell--<direction>), for text the letter, for symbol types the
  // symbol from the SVG sprite, for wall, window and door a line that
  // follows the neighbors. Floor is an empty .seating-cell.
  function renderCell(x, y) {
    if (!isInsideGrid(x, y)) return;
    const cellElement = cellElements[y * gridWidth + x];
    if (!cellElement) return;
    const cell = cellsByPosition.get(positionKey(x, y));
    let className = "seating-cell";
    if (cell) {
      className += ` seating-cell--${cell.type}`;
      if (cell.direction) className += ` seating-cell--${cell.direction}`;
    }
    const groupIndex = cell?.group ? findGroupIndex(cell.group) : -1;
    if (groupIndex >= 0) className += ` seating-cell--group-${groupColorNumber(groupIndex)}`;
    if (cell?.blocked) className += " seating-cell--blocked";
    cellElement.className = className;
    // seat label as tooltip (with the block and its reason); other cells have none
    if (cell && cell.type === SEAT_TILE_TYPE) cellElement.title = seatTooltip(cell);
    else cellElement.removeAttribute("title");

    if (cell && cell.type === SEAT_TILE_TYPE && cell.group) {
      // number in the seat; visible only on large cells (data-shows-numbers, CSS)
      const numberElement = document.createElement("span");
      numberElement.className = "seating-cell__number";
      numberElement.textContent = cell.number;
      cellElement.replaceChildren(numberElement);
    } else if (cell && cell.type === LABEL_TILE_TYPE) {
      cellElement.textContent = cell.text;
    } else if (cell && tileTypesByCode.get(cell.type)?.hasIcon) {
      cellElement.replaceChildren(createIcon(cell.type));
    } else if (cell && cell.type === WALL_TILE_TYPE) {
      cellElement.replaceChildren(createWallLine(wallConnections(x, y)));
    } else if (cell && (cell.type === WINDOW_TILE_TYPE || cell.type === DOOR_TILE_TYPE)) {
      cellElement.replaceChildren(createOpeningLine(cell.type, isHorizontalOpening(wallConnections(x, y))));
    } else {
      cellElement.replaceChildren();
    }
  }

  // renderAllCells redraws all cells without rebuilding the grid –
  // needed when the position of a group and thus its color changes.
  function renderAllCells() {
    for (let y = 0; y < gridHeight; y++) {
      for (let x = 0; x < gridWidth; x++) renderCell(x, y);
    }
  }

  // renderCellWithNeighbors redraws a cell and all eight neighbors –
  // walls, windows and doors there can change their shape or
  // alignment due to the change (e.g. a straight wall becomes a T-piece). Also the
  // diagonal neighbors: a new wall can create a diagonal arm there
  // or (because an orthogonal connection now exists) make one disappear.
  function renderCellWithNeighbors(x, y) {
    for (let offsetY = -1; offsetY <= 1; offsetY++) {
      for (let offsetX = -1; offsetX <= 1; offsetX++) renderCell(x + offsetX, y + offsetY);
    }
  }

  // isWallConnectingCell reports whether at (x, y) there is a cell to which a wall
  // connects (wallConnectingTypes). Outside the grid: no.
  function isWallConnectingCell(x, y) {
    if (!isInsideGrid(x, y)) return false;
    const cell = cellsByPosition.get(positionKey(x, y));
    return Boolean(cell) && wallConnectingTypes.has(cell.type);
  }

  // isWallCell reports whether at (x, y) there is a wall (not window/door) –
  // only walls connect diagonally.
  function isWallCell(x, y) {
    if (!isInsideGrid(x, y)) return false;
    return cellsByPosition.get(positionKey(x, y))?.type === WALL_TILE_TYPE;
  }

  // wallConnections returns to which sides and corners a cell borders
  // wall neighbors: { up, right, down, left, upRight, downRight,
  // downLeft, upLeft }, each true/false. A corner only counts if a wall
  // lies there and neither of the two adjacent orthogonal cells connects –
  // otherwise a small triangle would appear next to the corner (e.g. at the L).
  function wallConnections(x, y) {
    const up = isWallConnectingCell(x, y - 1);
    const right = isWallConnectingCell(x + 1, y);
    const down = isWallConnectingCell(x, y + 1);
    const left = isWallConnectingCell(x - 1, y);
    return {
      up,
      right,
      down,
      left,
      upRight: !up && !right && isWallCell(x + 1, y - 1),
      downRight: !down && !right && isWallCell(x + 1, y + 1),
      downLeft: !down && !left && isWallCell(x - 1, y + 1),
      upLeft: !up && !left && isWallCell(x - 1, y - 1),
    };
  }

  // isHorizontalOpening decides the alignment of window and door:
  // horizontal if a wall connects on the left or right, otherwise vertical
  // if one lies above or below – entirely without neighbors horizontal.
  function isHorizontalOpening(connections) {
    if (connections.left || connections.right) return true;
    return !(connections.up || connections.down);
  }

  // createLineSvg creates a cell SVG (viewBox 0 0 12 12) with one path;
  // pathAttributes sets stroke width, fill etc. The color comes via
  // currentColor from the CSS (color of the cell class).
  function createLineSvg(className, pathData, pathAttributes) {
    const svgElement = document.createElementNS(SVG_NAMESPACE, "svg");
    svgElement.setAttribute("class", className);
    svgElement.setAttribute("viewBox", "0 0 12 12");
    svgElement.setAttribute("aria-hidden", "true");
    const pathElement = document.createElementNS(SVG_NAMESPACE, "path");
    pathElement.setAttribute("d", pathData);
    for (const [name, value] of Object.entries(pathAttributes)) pathElement.setAttribute(name, value);
    svgElement.append(pathElement);
    return svgElement;
  }

  // createWallLine draws the wall as a line through the cell center with one
  // segment to each connected side – so straight lines, corners,
  // T-pieces and crosses arise by themselves. Without connection: a small square.
  function createWallLine(connections) {
    const segmentPaths = Object.keys(WALL_SEGMENT_PATHS)
      .filter((side) => connections[side])
      .map((side) => WALL_SEGMENT_PATHS[side]);
    if (segmentPaths.length === 0) {
      return createLineSvg("seating-cell__wall", LONE_WALL_PATH, { fill: "currentColor" });
    }
    return createLineSvg("seating-cell__wall", segmentPaths.join(""), {
      stroke: "currentColor",
      "stroke-width": "2.5",
      "stroke-linecap": "square",
      fill: "none",
    });
  }

  // createOpeningLine draws a window (solid, thicker than the wall) or
  // door (dashed) as a line across the whole cell, horizontal or vertical.
  function createOpeningLine(tileType, isHorizontal) {
    const pathAttributes = { stroke: "currentColor", "stroke-width": "3.5", fill: "none" };
    // door dashed; the window with square ends, so that it reaches over the
    // grid gap and neighboring window cells connect without a gap
    if (tileType === DOOR_TILE_TYPE) pathAttributes["stroke-dasharray"] = "2 2";
    else pathAttributes["stroke-linecap"] = "square";
    return createLineSvg(
      `seating-cell__${tileType}`,
      isHorizontal ? HORIZONTAL_OPENING_PATH : VERTICAL_OPENING_PATH,
      pathAttributes,
    );
  }

  // renderToolPreviews fills the previews of wall, window and door in the
  // toolbar with the same lines as in the grid: the wall as a cross
  // (all four sides connected), window and door horizontal.
  function renderToolPreviews() {
    const allSidesConnected = { up: true, right: true, down: true, left: true };
    for (const button of tileTypeButtons) {
      const previewElement = button.querySelector(".seating-tool__preview");
      const tileType = button.dataset.tileType;
      if (!previewElement) continue;
      if (tileType === WALL_TILE_TYPE) {
        previewElement.replaceChildren(createWallLine(allSidesConnected));
      } else if (tileType === WINDOW_TILE_TYPE || tileType === DOOR_TILE_TYPE) {
        previewElement.replaceChildren(createOpeningLine(tileType, true));
      }
    }
  }

  // createIcon creates <svg class="seating-cell__icon"><use href="…#<type>"></use></svg>.
  function createIcon(tileType) {
    const iconElement = document.createElementNS(SVG_NAMESPACE, "svg");
    iconElement.setAttribute("class", "seating-cell__icon");
    iconElement.setAttribute("aria-hidden", "true");
    const useElement = document.createElementNS(SVG_NAMESPACE, "use");
    useElement.setAttribute("href", `${ICON_SPRITE_URL}#${tileType}`);
    iconElement.append(useElement);
    return iconElement;
  }

  // ---------- Changing cells ----------

  // writeCell sets a cell (null = floor), redraws it together with its neighbors
  // (walls connect) and counts the seats – in total and per
  // group. Unchanged cells are skipped. All changes to
  // cells go through here (except resizing and undo).
  function writeCell(x, y, newCell) {
    if (!isInsideGrid(x, y)) return;
    const key = positionKey(x, y);
    const oldCell = cellsByPosition.get(key) || null;
    if (isSameCell(oldCell, newCell)) return;

    if (oldCell?.type === SEAT_TILE_TYPE) {
      seatCount--;
      if (oldCell.blocked) blockedSeatCount--;
      changeGroupSeatCount(oldCell.group || "", -1);
      // The highest number of the group may have just been removed
      if (oldCell.group) highestNumberByGroupName.delete(oldCell.group);
    }
    if (newCell?.type === SEAT_TILE_TYPE) {
      seatCount++;
      if (newCell.blocked) blockedSeatCount++;
      changeGroupSeatCount(newCell.group || "", 1);
      const highestNumber = highestNumberByGroupName.get(newCell.group);
      if (highestNumber !== undefined && newCell.number > highestNumber) {
        highestNumberByGroupName.set(newCell.group, newCell.number);
      }
    }
    if (newCell) cellsByPosition.set(key, newCell);
    else cellsByPosition.delete(key);

    renderCellWithNeighbors(x, y);
    markDirty();
    updateSeatCount();
  }

  // changeGroupSeatCount changes the number of seats of a group ("" = no group) by delta.
  function changeGroupSeatCount(groupName, delta) {
    seatCountByGroupName.set(groupName, (seatCountByGroupName.get(groupName) || 0) + delta);
  }

  // cellFromActiveTool builds the cell that the active tool sets at (x, y):
  // null for the eraser, for types with a direction with the chosen direction.
  // A new seat goes into the active group; a seat that is already there
  // stays unchanged (its group and number remain). Every other
  // type replaces the cell entirely – a painted-over seat thus loses group and
  // number, the other numbers do not change.
  function cellFromActiveTool(x, y) {
    if (activeTileType === ERASER_TILE_TYPE) return null;
    if (activeTileType === SEAT_TILE_TYPE) {
      const existingCell = cellsByPosition.get(positionKey(x, y));
      if (existingCell?.type === SEAT_TILE_TYPE) return existingCell;
      return assignSeatToGroup({ x, y, type: SEAT_TILE_TYPE }, activeGroupName);
    }
    const cell = { x, y, type: activeTileType };
    const { directionKind } = tileTypesByCode.get(activeTileType);
    if (directionKind) cell.direction = activeDirectionByKind[directionKind];
    return cell;
  }

  // setCell applies the active tool to a cell (painting, rectangle).
  // "Gruppe zuweisen", "Sperren" and "Entsperren" only act on seats and change only their group or block.
  function setCell(x, y) {
    if (activeSeatTool === ASSIGN_GROUP_TOOL) {
      const cell = cellsByPosition.get(positionKey(x, y));
      if (cell?.type === SEAT_TILE_TYPE) writeCell(x, y, assignSeatToGroup(cell, activeGroupName));
      return;
    }
    if (activeSeatTool === BLOCK_SEAT_TOOL || activeSeatTool === UNBLOCK_SEAT_TOOL) {
      const cell = cellsByPosition.get(positionKey(x, y));
      if (cell?.type === SEAT_TILE_TYPE) writeCell(x, y, withBlock(cell, activeSeatTool === BLOCK_SEAT_TOOL ? readBlockNote() : null));
      return;
    }
    writeCell(x, y, cellFromActiveTool(x, y));
  }

  // editSeatNumber asks (tool "Nummer ändern") for a new number
  // for the seat at (x, y) and sets it, if it is 1–MAX_SEAT_NUMBER and still free in the
  // group – as its own undo step. Other cells: nothing.
  function editSeatNumber(x, y) {
    const cell = cellsByPosition.get(positionKey(x, y));
    if (cell?.type !== SEAT_TILE_TYPE) return;
    if (!cell.group) {
      showToast("error", editorMessage("seat_has_no_group"));
      return;
    }
    const answer = prompt(editorMessage("new_number_prompt", { seat: seatLabel(cell) }), String(cell.number));
    if (answer === null) return; // cancelled
    const trimmedAnswer = answer.trim();
    const newNumber = Number(trimmedAnswer);
    if (!/^[0-9]+$/.test(trimmedAnswer) || newNumber < 1 || newNumber > MAX_SEAT_NUMBER) {
      showToast("error", editorMessage("number_invalid", { max: MAX_SEAT_NUMBER }));
      return;
    }
    if (newNumber === cell.number) return;
    if (seatsOfGroup(cell.group).some((seat) => seat.number === newNumber)) {
      showToast("error", editorMessage("seat_number_taken", { seat: formatSeatLabel(cell.group, newNumber) }));
      return;
    }
    runAsOneUndoStep(() => writeCell(x, y, { ...cell, number: newNumber }));
  }

  // VISIBLE_CHARACTER_PATTERN matches what may stand alone in a text field – letter,
  // digit, punctuation or symbol, the same rule as isVisibleCharacter in
  // internal/locations. Everything else (spaces, zero width joiner, variation
  // selectors …) would be an invisible but occupied field.
  const VISIBLE_CHARACTER_PATTERN = /^[\p{L}\p{N}\p{P}\p{S}]$/u;

  // writeText writes the text from the input field starting at (x, y) – one character per
  // cell, horizontal or vertical. Spaces and invisible characters become floor; what would go over the
  // edge is dropped. Array.from splits by Unicode characters (like the
  // server: exactly one rune per cell), not by UTF-16 units.
  function writeText(startX, startY) {
    const characters = Array.from(labelTextInput.value);
    if (characters.length === 0) {
      showToast("error", editorMessage("label_text_missing"));
      labelTextInput.focus();
      return;
    }
    const isVertical = editorElement.querySelector('input[name="text_orientation"]:checked')?.value === "vertical";
    runAsOneUndoStep(() => {
      characters.forEach((character, index) => {
        const x = isVertical ? startX : startX + index;
        const y = isVertical ? startY + index : startY;
        if (!isInsideGrid(x, y)) return;
        writeCell(x, y, VISIBLE_CHARACTER_PATTERN.test(character) ? { x, y, type: LABEL_TILE_TYPE, text: character } : null);
      });
    });
  }

  // ---------- Painting and rectangle (mouse, pen, finger) ----------

  // Painting: pointerdown sets the first cell, pointerover with the button held down
  // every further one, pointerup (on document, also outside the grid) ends it.
  // Rectangle: pointerdown notes the corner, pointerover shows the selection,
  // pointerup fills it. Text: one click writes the text starting at the cell.
  gridElement.addEventListener("pointerdown", (event) => {
    if (event.button !== 0) return; // only the left mouse button or finger/pen
    const cellElement = findCellElement(event);
    if (!cellElement) return;
    event.preventDefault();
    // Finger and pen "capture" the pointer automatically – then pointerover
    // would never reach other cells. Therefore release it again
    // (setPointerCapture is deliberately not used).
    if (cellElement.hasPointerCapture(event.pointerId)) cellElement.releasePointerCapture(event.pointerId);
    // preventDefault also prevents the focus from moving into the grid – an
    // input field would keep it, and R/Ctrl+Z would go to the field instead of the plan.
    if (isTypingTarget(document.activeElement)) document.activeElement.blur();

    const { x, y } = readCellPosition(cellElement);
    hasWarnedFullGroup = false;
    if (activeSeatTool === EDIT_NUMBER_TOOL) {
      editSeatNumber(x, y);
      return;
    }
    if (!activeSeatTool && tileTypesByCode.get(activeTileType)?.hasText) {
      writeText(x, y);
      return;
    }
    isPointerDown = true;
    if (activeToolMode === "rectangle") {
      rectangleStart = { x, y };
      rectangleEnd = { x, y };
      showRectangleSelection();
      return;
    }
    pushUndo();
    changeCountAtStrokeStart = changeCount;
    setCell(x, y);
  });

  gridElement.addEventListener("pointerover", (event) => {
    if (!isPointerDown) return;
    const cellElement = findCellElement(event);
    if (!cellElement) return;
    const { x, y } = readCellPosition(cellElement);
    if (rectangleStart) {
      rectangleEnd = { x, y };
      showRectangleSelection();
    } else {
      setCell(x, y);
    }
  });

  document.addEventListener("pointerup", () => finishPointerAction(true));
  document.addEventListener("pointercancel", () => finishPointerAction(false));

  // finishPointerAction ends painting or the rectangle. For the rectangle the
  // selection is filled (not on pointercancel, e.g. when the system takes over the
  // gesture). A stroke without change leaves no undo step.
  function finishPointerAction(shouldApply) {
    if (!isPointerDown) return;
    isPointerDown = false;
    if (rectangleStart) {
      if (shouldApply) fillRectangle();
      clearRectangleSelection();
      rectangleStart = null;
      rectangleEnd = null;
      return;
    }
    if (changeCount === changeCountAtStrokeStart) discardLastUndo();
  }

  // rectangleBounds returns the corners of the selection, regardless of the direction it was dragged in.
  function rectangleBounds() {
    return {
      minX: Math.min(rectangleStart.x, rectangleEnd.x),
      maxX: Math.max(rectangleStart.x, rectangleEnd.x),
      minY: Math.min(rectangleStart.y, rectangleEnd.y),
      maxY: Math.max(rectangleStart.y, rectangleEnd.y),
    };
  }

  // showRectangleSelection marks the cells of the current selection (.is-selected).
  function showRectangleSelection() {
    clearRectangleSelection();
    const { minX, maxX, minY, maxY } = rectangleBounds();
    for (let y = minY; y <= maxY; y++) {
      for (let x = minX; x <= maxX; x++) {
        const cellElement = cellElements[y * gridWidth + x];
        cellElement.classList.add("is-selected");
        selectedCellElements.push(cellElement);
      }
    }
  }

  // clearRectangleSelection removes the marking of the selection.
  function clearRectangleSelection() {
    for (const cellElement of selectedCellElements) cellElement.classList.remove("is-selected");
    selectedCellElements = [];
  }

  // fillRectangle fills the selection with the active tool – one undo step.
  function fillRectangle() {
    const { minX, maxX, minY, maxY } = rectangleBounds();
    clearRectangleSelection();
    runAsOneUndoStep(() => {
      for (let y = minY; y <= maxY; y++) {
        for (let x = minX; x <= maxX; x++) setCell(x, y);
      }
    });
  }

  // ---------- Resizing ----------

  // resizeGrid changes the grid size to newWidth × newHeight (MIN_GRID_SIZE–MAX_GRID_SIZE). If occupied
  // cells would be dropped, it asks first. Existing cells keep
  // their position (top left stays where it is).
  function resizeGrid(newWidth, newHeight) {
    const isValidSize = (size) => Number.isInteger(size) && size >= MIN_GRID_SIZE && size <= MAX_GRID_SIZE;
    if (!isValidSize(newWidth) || !isValidSize(newHeight)) {
      showToast("error", editorMessage("grid_size_invalid", { min: MIN_GRID_SIZE, max: MAX_GRID_SIZE }));
      return;
    }
    if (newWidth === gridWidth && newHeight === gridHeight) return;

    const cellsOutside = [...cellsByPosition.values()].filter((cell) => cell.x >= newWidth || cell.y >= newHeight);
    if (
      cellsOutside.length > 0 &&
      !confirm(editorMessage("confirm_remove_outside_cells", { count: cellsOutside.length }))
    ) {
      return;
    }

    pushUndo();
    for (const cell of cellsOutside) cellsByPosition.delete(positionKey(cell.x, cell.y));
    highestNumberByGroupName.clear(); // removed seats may have had the highest numbers
    gridWidth = newWidth;
    gridHeight = newHeight;
    recountSeats();
    renderGrid();
    markDirty();
  }

  // resizeGridFromInputs reads width and height from the bar and changes the size.
  function resizeGridFromInputs() {
    resizeGrid(Number(widthInput.value), Number(heightInput.value));
  }

  // ---------- Zoom ----------

  // applyZoom sets the cell size of the current level and disables the buttons at the ends.
  // From MIN_ZOOM_PX_FOR_NUMBERS on, the CSS shows the seat numbers (data-shows-numbers).
  function applyZoom() {
    const cellSizePx = ZOOM_STEPS_PX[zoomStepIndex];
    editorElement.style.setProperty("--seating-cell-size", `${cellSizePx}px`);
    editorElement.dataset.showsNumbers = String(cellSizePx >= MIN_ZOOM_PX_FOR_NUMBERS);
    zoomOutButton.disabled = zoomStepIndex === 0;
    zoomInButton.disabled = zoomStepIndex === ZOOM_STEPS_PX.length - 1;
  }

  // changeZoom goes one level larger (+1) or smaller (-1).
  function changeZoom(stepDelta) {
    zoomStepIndex = Math.min(ZOOM_STEPS_PX.length - 1, Math.max(0, zoomStepIndex + stepDelta));
    applyZoom();
  }

  // ---------- Undo ----------

  // pushUndo records the current state (size, cells, groups and active
  // group) before a change. Cell and group objects are only
  // referenced, not copied (they are never changed, only replaced).
  function pushUndo() {
    undoStack.push({
      width: gridWidth,
      height: gridHeight,
      cells: [...cellsByPosition.values()],
      seatGroups: [...seatGroups],
      activeGroupName,
    });
    if (undoStack.length > MAX_UNDO_STEPS) undoStack.shift();
    updateUndoButton();
  }

  // discardLastUndo discards the last recorded state (the action changed nothing).
  function discardLastUndo() {
    undoStack.pop();
    updateUndoButton();
  }

  // runAsOneUndoStep runs a change to many cells as one
  // undo step – and discards it if nothing has changed.
  function runAsOneUndoStep(applyChanges) {
    pushUndo();
    const changeCountBefore = changeCount;
    applyChanges();
    if (changeCount === changeCountBefore) discardLastUndo();
  }

  // undo restores the last recorded state (size, cells,
  // groups, input fields).
  function undo() {
    const snapshot = undoStack.pop();
    updateUndoButton();
    if (!snapshot) return;
    gridWidth = snapshot.width;
    gridHeight = snapshot.height;
    widthInput.value = gridWidth;
    heightInput.value = gridHeight;
    cellsByPosition.clear();
    for (const cell of snapshot.cells) cellsByPosition.set(positionKey(cell.x, cell.y), cell);
    seatGroups = snapshot.seatGroups;
    activeGroupName = snapshot.activeGroupName;
    highestNumberByGroupName.clear();
    recountSeats();
    renderGrid();
    renderGroupList();
    markDirty();
  }

  // updateUndoButton disables "Rückgängig" as long as there is nothing to undo.
  function updateUndoButton() {
    undoButton.disabled = undoStack.length === 0;
  }

  // ---------- Seats and unsaved changes ----------

  // recountSeats recounts the seats, in total and per group (at the start,
  // after resizing and undo); while painting, writeCell counts along instead of
  // going through all cells every time.
  function recountSeats() {
    seatCount = 0;
    blockedSeatCount = 0;
    seatCountByGroupName.clear();
    for (const cell of cellsByPosition.values()) {
      if (cell.type !== SEAT_TILE_TYPE) continue;
      seatCount++;
      if (cell.blocked) blockedSeatCount++;
      changeGroupSeatCount(cell.group || "", 1);
    }
    updateSeatCount();
  }

  // updateSeatCount shows the number of seats in the bar ("Plätze: n ·
  // ohne Gruppe: m · gesperrt: k") and per group in the group area.
  function updateSeatCount() {
    seatCountElement.textContent = seatCount;
    ungroupedSeatCountElement.textContent = seatCountByGroupName.get("") || 0;
    blockedSeatCountElement.textContent = blockedSeatCount;
    for (const countElement of groupListElement.querySelectorAll("[data-group-count]")) {
      countElement.textContent = seatCountByGroupName.get(countElement.dataset.groupCount) || 0;
    }
  }

  // markDirty records an unsaved change and shows the notice (.is-dirty).
  function markDirty() {
    changeCount++;
    hasUnsavedChanges = true;
    editorElement.classList.add("is-dirty");
  }

  // markSaved removes the notice again.
  function markSaved() {
    hasUnsavedChanges = false;
    editorElement.classList.remove("is-dirty");
  }

  // When leaving the page with unsaved changes, the browser asks.
  window.addEventListener("beforeunload", (event) => {
    if (!hasUnsavedChanges) return;
    event.preventDefault();
    event.returnValue = ""; // older browsers need a value
  });

  // ---------- Saving ----------

  // save sends name, size, cells and groups to the server – as URLSearchParams like
  // a form (r.ParseForm does not evaluate FormData/multipart). The header
  // HX-Request ensures that the server also returns errors as plain text;
  // the response appears as a toast. If something changes during saving,
  // the notice "Ungespeicherte Änderungen" stays. If someone else saved the plan
  // since it was loaded, the server answers 409 with the request to reload –
  // the toast shows it like every other error, the changes stay unsaved.
  async function save() {
    if (isSaving) return;
    isSaving = true;
    saveButton.classList.add("htmx-request"); // same loading state as HTMX buttons
    const changeCountAtSave = changeCount;
    try {
      const response = await fetch(saveURL, {
        method: "POST",
        headers: { "HX-Request": "true" },
        body: new URLSearchParams({
          name: nameInput.value.trim(),
          width: gridWidth,
          height: gridHeight,
          cells: JSON.stringify([...cellsByPosition.values()]),
          groups: JSON.stringify(seatGroups),
          version: planVersion,
        }),
      });
      const message = (await response.text()).trim();
      if (response.ok) {
        planVersion = response.headers.get("X-Seating-Plan-Version") || planVersion;
        if (changeCount === changeCountAtSave) markSaved();
        showToast("success", message || editorMessage("plan_saved"));
      } else if (response.status === 401) {
        // session expired: do not redirect, otherwise the changes would be lost
        showToast("error", editorMessage("not_saved_login_expired"));
      } else {
        showToast("error", message || editorMessage("http_error", { status: response.status }));
      }
    } catch {
      showToast("error", editorMessage("server_unreachable"));
    } finally {
      isSaving = false;
      saveButton.classList.remove("htmx-request");
    }
  }

  // ---------- Choosing tools ----------

  // selectTileType makes a cell type (or the eraser) the active tool.
  // aria-pressed also controls which options (direction, text) the CSS shows.
  function selectTileType(tileType) {
    activeTileType = tileType;
    activeSeatTool = "";
    for (const button of tileTypeButtons) {
      button.setAttribute("aria-pressed", String(button.dataset.tileType === tileType));
    }
    for (const button of seatToolButtons) button.setAttribute("aria-pressed", "false");
  }

  // selectSeatTool makes "Gruppe zuweisen", "Nummer ändern", "Sperren" or "Entsperren" the active
  // tool. The cell type is remembered, but no longer pressed – so
  // the CSS also hides direction and text.
  function selectSeatTool(seatTool) {
    activeSeatTool = seatTool;
    for (const button of tileTypeButtons) button.setAttribute("aria-pressed", "false");
    for (const button of seatToolButtons) {
      button.setAttribute("aria-pressed", String(button.dataset.tool === seatTool));
    }
  }

  // selectDirection chooses the direction for a kind (only arrow now) and marks the button.
  function selectDirection(directionKind, direction) {
    activeDirectionByKind[directionKind] = direction;
    for (const button of directionButtons) {
      if (button.dataset.directionGroup !== directionKind) continue;
      button.setAttribute("aria-pressed", String(button.dataset.direction === direction));
    }
  }

  // rotateActiveDirection rotates the direction of the active cell type further
  // (arrows only: up → right → down → left).
  function rotateActiveDirection() {
    if (activeSeatTool) return; // seat tools have no direction
    const directionKind = tileTypesByCode.get(activeTileType)?.directionKind;
    if (!directionKind) return;
    const directions = directionsByKind[directionKind];
    const nextIndex = (directions.indexOf(activeDirectionByKind[directionKind]) + 1) % directions.length;
    selectDirection(directionKind, directions[nextIndex]);
  }

  // ---------- Group area in the side bar ----------

  // renderGroupList rebuilds the group area from seatGroups: first
  // "ohne Gruppe", then per group selection (active group), color, name,
  // number of seats and delete, below it order and "Nummerieren". After
  // every change to the groups again – updateSeatCount keeps the counts current.
  function renderGroupList() {
    const rowElements = [createUngroupedRow()];
    seatGroups.forEach((seatGroup, groupIndex) => rowElements.push(createGroupRow(seatGroup, groupIndex)));
    groupListElement.replaceChildren(...rowElements);
    addGroupButton.disabled = seatGroups.length >= MAX_GROUP_COUNT;
    updateSeatCount();
  }

  // createElement creates an element with class, attributes and text.
  function createElement(tagName, className, attributes = {}, textContent = "") {
    const element = document.createElement(tagName);
    if (className) element.className = className;
    for (const [name, value] of Object.entries(attributes)) element.setAttribute(name, value);
    if (textContent) element.textContent = textContent;
    return element;
  }

  // createActiveGroupRadio creates the radio button that makes a group ("" =
  // no group) the active one.
  function createActiveGroupRadio(groupName, accessibleLabel) {
    const radio = createElement("input", "seating-group__radio", {
      type: "radio",
      name: "active_group",
      value: groupName,
      "aria-label": accessibleLabel,
    });
    radio.checked = groupName === activeGroupName;
    return radio;
  }

  // createUngroupedRow creates the row "ohne Gruppe" with the number of
  // seats without a group; as a <label>, so that a click on the text selects it.
  function createUngroupedRow() {
    const rowElement = createElement("label", "seating-group seating-group--none");
    const lineElement = createElement("span", "seating-group__line");
    lineElement.append(
      createActiveGroupRadio("", editorMessage("without_group")),
      createElement("span", "seating-group__swatch seating-group__swatch--none"),
      createElement("span", "seating-group__label", {}, editorMessage("without_group")),
      createElement("span", "seating-group__count", { "data-group-count": "", title: editorMessage("seats_without_group") }),
    );
    rowElement.append(lineElement);
    return rowElement;
  }

  // createGroupRow creates the two rows of a group. The elements carry
  // data-group-action; the events are handled by a listener on the container
  // (handleGroupListChange, handleGroupListClick).
  function createGroupRow(seatGroup, groupIndex) {
    const rowElement = createElement("div", "seating-group", { "data-group-name": seatGroup.name });

    const firstLineElement = createElement("div", "seating-group__line");
    const groupNameInput = createElement("input", "seating-group__name", {
      type: "text",
      maxlength: "5",
      "aria-label": editorMessage("group_name_label"),
      "data-group-action": "rename",
    });
    groupNameInput.value = seatGroup.name;
    firstLineElement.append(
      createActiveGroupRadio(seatGroup.name, editorMessage("group_active_label", { group: seatGroup.name })),
      createElement("span", `seating-group__swatch seating-group__swatch--${groupColorNumber(groupIndex)}`),
      groupNameInput,
      createElement("span", "seating-group__count", { "data-group-count": seatGroup.name, title: editorMessage("seats_in_group") }),
      createElement(
        "button",
        "btn btn--small btn--danger seating-group__delete",
        { type: "button", "data-group-action": "delete", "aria-label": editorMessage("group_delete_label", { group: seatGroup.name }), title: editorMessage("delete") },
        "×",
      ),
    );

    const secondLineElement = createElement("div", "seating-group__line seating-group__line--numbering");
    const numberingSelect = createElement("select", "seating-group__numbering", {
      "aria-label": editorMessage("numbering_order_label"),
      "data-group-action": "numbering",
    });
    for (const [numbering, label] of Object.entries(NUMBERING_LABELS)) {
      const option = createElement("option", "", { value: numbering }, label);
      option.selected = numbering === seatGroup.numbering;
      numberingSelect.append(option);
    }
    secondLineElement.append(
      numberingSelect,
      createElement("button", "btn btn--small", { type: "button", "data-group-action": "number" }, editorMessage("renumber")),
    );

    rowElement.append(firstLineElement, secondLineElement);
    return rowElement;
  }

  // firstFreeGroupName returns the name for a new group: the first
  // free letter A–Z, if all are taken, G1, G2 …
  function firstFreeGroupName() {
    for (let letterCode = 65; letterCode <= 90; letterCode++) {
      const letter = String.fromCharCode(letterCode);
      if (!isNameTaken(letter, null)) return letter;
    }
    for (let suffix = 1; ; suffix++) {
      if (!isNameTaken(`G${suffix}`, null)) return `G${suffix}`;
    }
  }

  // addGroup creates a group with a free name (numbered row by row)
  // and makes it the active one – new seats then go straight into it.
  function addGroup() {
    if (seatGroups.length >= MAX_GROUP_COUNT) {
      showToast("error", editorMessage("too_many_groups", { max: MAX_GROUP_COUNT }));
      return;
    }
    pushUndo();
    const groupName = firstFreeGroupName();
    seatGroups = [...seatGroups, { name: groupName, numbering: NUMBERING_ROWS }];
    activeGroupName = groupName;
    markDirty();
    renderGroupList();
  }

  // renameGroup renames a group and rewrites all its seats.
  // Invalid or already taken names (ignoring case) are rejected
  // with a message, and the old name is put back into the field.
  function renameGroup(oldName, groupNameInput) {
    const newName = groupNameInput.value.trim();
    if (newName === oldName) {
      groupNameInput.value = oldName;
      return;
    }
    if (!SEAT_GROUP_NAME_PATTERN.test(newName)) {
      showToast("error", editorMessage("group_name_invalid", { name: newName }));
      groupNameInput.value = oldName;
      return;
    }
    if (isNameTaken(newName, oldName)) {
      showToast("error", editorMessage("group_name_taken", { name: newName }));
      groupNameInput.value = oldName;
      return;
    }
    runAsOneUndoStep(() => {
      seatGroups = seatGroups.map((seatGroup) => (seatGroup.name === oldName ? { ...seatGroup, name: newName } : seatGroup));
      if (activeGroupName === oldName) activeGroupName = newName;
      for (const cell of seatsOfGroup(oldName)) writeCell(cell.x, cell.y, { ...cell, group: newName });
      highestNumberByGroupName.delete(newName);
      markDirty(); // even a group without seats is a change
    });
    renderGroupList();
  }

  // changeGroupNumbering changes the order in which "Nummerieren" counts through the
  // seats of the group (the numbers themselves stay).
  function changeGroupNumbering(groupName, numbering) {
    if (!NUMBERING_LABELS[numbering]) return;
    pushUndo();
    seatGroups = seatGroups.map((seatGroup) => (seatGroup.name === groupName ? { ...seatGroup, numbering } : seatGroup));
    markDirty();
  }

  // numberGroupAfterConfirm renumbers a group (button "Nummerieren");
  // if it already has seats, it asks first, because their numbers change.
  function numberGroupAfterConfirm(groupName) {
    const seatGroup = seatGroups[findGroupIndex(groupName)];
    const seatsInGroup = seatCountByGroupName.get(groupName) || 0;
    if (!seatGroup || seatsInGroup === 0) return;
    const numberingLabel = NUMBERING_LABELS[seatGroup.numbering];
    if (!confirm(editorMessage("confirm_renumber", { group: groupName, numbering: numberingLabel }))) {
      return;
    }
    numberGroup(groupName);
  }

  // deleteGroup deletes a group after a confirmation; its seats stay,
  // but lose group and number. The groups behind it move up and
  // thereby change their color – that is why the whole grid is redrawn.
  function deleteGroup(groupName) {
    const seatsInGroup = seatCountByGroupName.get(groupName) || 0;
    if (!confirm(editorMessage("confirm_delete_group", { group: groupName, count: seatsInGroup }))) {
      return;
    }
    runAsOneUndoStep(() => {
      for (const cell of seatsOfGroup(groupName)) writeCell(cell.x, cell.y, assignSeatToGroup(cell, ""));
      seatGroups = seatGroups.filter((seatGroup) => seatGroup.name !== groupName);
      if (activeGroupName === groupName) activeGroupName = "";
      highestNumberByGroupName.delete(groupName);
      markDirty();
    });
    renderAllCells();
    renderGroupList();
  }

  // handleGroupListChange handles changes in the group area: active
  // group (radio), name (on change, i.e. after leaving the field or
  // Enter) and order.
  function handleGroupListChange(event) {
    const target = event.target;
    if (target.matches('input[name="active_group"]')) {
      if (target.checked) activeGroupName = target.value;
      return;
    }
    const groupName = target.closest("[data-group-name]")?.dataset.groupName;
    if (groupName === undefined) return;
    if (target.dataset.groupAction === "rename") renameGroup(groupName, target);
    else if (target.dataset.groupAction === "numbering") changeGroupNumbering(groupName, target.value);
  }

  // handleGroupListClick handles the buttons "Nummerieren" and "Löschen".
  function handleGroupListClick(event) {
    const button = event.target.closest("button[data-group-action]");
    if (!button) return;
    const groupName = button.closest("[data-group-name]").dataset.groupName;
    if (button.dataset.groupAction === "number") numberGroupAfterConfirm(groupName);
    else if (button.dataset.groupAction === "delete") deleteGroup(groupName);
  }

  // ---------- Controls ----------

  for (const button of tileTypeButtons) {
    button.addEventListener("click", () => selectTileType(button.dataset.tileType));
  }
  for (const button of seatToolButtons) {
    button.addEventListener("click", () => selectSeatTool(button.dataset.tool));
  }
  for (const button of directionButtons) {
    button.addEventListener("click", () => selectDirection(button.dataset.directionGroup, button.dataset.direction));
  }
  for (const radio of editorElement.querySelectorAll('input[name="tool_mode"]')) {
    radio.addEventListener("change", () => {
      if (radio.checked) activeToolMode = radio.value;
    });
  }

  editorElement.querySelector('[data-editor-action="resize"]').addEventListener("click", resizeGridFromInputs);
  undoButton.addEventListener("click", undo);
  addGroupButton.addEventListener("click", addGroup);
  groupListElement.addEventListener("change", handleGroupListChange);
  groupListElement.addEventListener("click", handleGroupListClick);
  // Enter in the name field of a group takes over the name (triggers change)
  groupListElement.addEventListener("keydown", (event) => {
    if (event.key === "Enter" && event.target.dataset.groupAction === "rename") {
      event.preventDefault();
      event.target.blur();
    }
  });
  saveButton.addEventListener("click", save);
  zoomOutButton.addEventListener("click", () => changeZoom(-1));
  zoomInButton.addEventListener("click", () => changeZoom(1));

  // A changed name is an unsaved change (it is saved together with the plan)
  nameInput.addEventListener("input", markDirty);

  // Enter in width/height changes the size (instead of doing nothing)
  for (const sizeInput of [widthInput, heightInput]) {
    sizeInput.addEventListener("keydown", (event) => {
      if (event.key !== "Enter") return;
      event.preventDefault();
      resizeGridFromInputs();
    });
  }

  // Keyboard shortcut: Ctrl+S saves (also from an input field – there one types
  // nothing with Ctrl+S, and otherwise the browser would open "Seite speichern").
  // Ctrl+Z and R do not apply while an input field has the focus.
  document.addEventListener("keydown", (event) => {
    const hasCommandKey = event.ctrlKey || event.metaKey;
    const key = (event.key || "").toLowerCase(); // autofill fires keydown without key
    if (hasCommandKey && !event.altKey && !event.shiftKey && key === "s") {
      event.preventDefault();
      save();
      return;
    }
    if (isTypingTarget(event.target)) return;
    if (hasCommandKey && !event.altKey && !event.shiftKey && key === "z") {
      event.preventDefault();
      undo();
      return;
    }
    if (!hasCommandKey && !event.altKey && key === "r") {
      event.preventDefault();
      rotateActiveDirection();
    }
  });

  // ---------- Start ----------

  recountSeats();
  applyZoom();
  renderToolPreviews();
  renderGrid();
  renderGroupList();
})();
