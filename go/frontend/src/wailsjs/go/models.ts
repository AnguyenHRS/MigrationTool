export namespace agent {
	
	export class Event {
	    input?: string;
	    kind: string;
	    text?: string;
	    tool?: string;
	
	    static createFrom(source: any = {}) {
	        return new Event(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.input = source["input"];
	        this.kind = source["kind"];
	        this.text = source["text"];
	        this.tool = source["tool"];
	    }
	}

}

export namespace catalogue {
	
	export class Item {
	    code: string;
	    description: string;
	    group?: string;
	    next?: string[];
	    global?: boolean;
	    sellStart?: string;
	    sellEnd?: string;
	
	    static createFrom(source: any = {}) {
	        return new Item(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.code = source["code"];
	        this.description = source["description"];
	        this.group = source["group"];
	        this.next = source["next"];
	        this.global = source["global"];
	        this.sellStart = source["sellStart"];
	        this.sellEnd = source["sellEnd"];
	    }
	}

}

export namespace config {
	
	export class EnvStatus {
	    allowProduction: boolean;
	    enterpriseId: string;
	    exists: boolean;
	    hotelId: string;
	    host: string;
	    path: string;
	    problems: string[];
	    scope: string;
	    set: Record<string, boolean>;
	    uat: boolean;
	    url: string;
	
	    static createFrom(source: any = {}) {
	        return new EnvStatus(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.allowProduction = source["allowProduction"];
	        this.enterpriseId = source["enterpriseId"];
	        this.exists = source["exists"];
	        this.hotelId = source["hotelId"];
	        this.host = source["host"];
	        this.path = source["path"];
	        this.problems = source["problems"];
	        this.scope = source["scope"];
	        this.set = source["set"];
	        this.uat = source["uat"];
	        this.url = source["url"];
	    }
	}

}

export namespace excelmap {
	
	export class Problem {
	    cell: string;
	    file: string;
	    problem: string;
	
	    static createFrom(source: any = {}) {
	        return new Problem(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.cell = source["cell"];
	        this.file = source["file"];
	        this.problem = source["problem"];
	    }
	}

}

export namespace license {
	
	export class Status {
	    id: string;
	    customer: string;
	    hotel: string;
	    from: string;
	    to: string;
	    daysLeft: number;
	    warn: boolean;
	
	    static createFrom(source: any = {}) {
	        return new Status(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.customer = source["customer"];
	        this.hotel = source["hotel"];
	        this.from = source["from"];
	        this.to = source["to"];
	        this.daysLeft = source["daysLeft"];
	        this.warn = source["warn"];
	    }
	}

}

export namespace localcli {
	
	export class Found {
	    kind: string;
	    path: string;
	    version: string;
	
	    static createFrom(source: any = {}) {
	        return new Found(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.kind = source["kind"];
	        this.path = source["path"];
	        this.version = source["version"];
	    }
	}

}

export namespace mapping {
	
	export class Entry {
	    cloud: string;
	    v5: string[];
	
	    static createFrom(source: any = {}) {
	        return new Entry(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.cloud = source["cloud"];
	        this.v5 = source["v5"];
	    }
	}
	export class Doc {
	    defaultValue: string;
	    migrateAsIs: boolean;
	    collection: Entry[];
	
	    static createFrom(source: any = {}) {
	        return new Doc(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.defaultValue = source["defaultValue"];
	        this.migrateAsIs = source["migrateAsIs"];
	        this.collection = this.convertValues(source["collection"], Entry);
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}

}

export namespace monitor {
	
	export class Field {
	    name: string;
	    v5: string;
	    oc: string;
	    same: boolean;
	
	    static createFrom(source: any = {}) {
	        return new Field(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.name = source["name"];
	        this.v5 = source["v5"];
	        this.oc = source["oc"];
	        this.same = source["same"];
	    }
	}
	export class GateCheck {
	    id: string;
	    label: string;
	    pass: boolean;
	    detail: string;
	    link?: string;
	
	    static createFrom(source: any = {}) {
	        return new GateCheck(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.label = source["label"];
	        this.pass = source["pass"];
	        this.detail = source["detail"];
	        this.link = source["link"];
	    }
	}
	export class InHouseRow {
	    state: string;
	    v5Id?: string;
	    v5Confirmation?: string;
	    ocId?: string;
	    ocConfirmation?: string;
	    room: string;
	    arrival: string;
	    departure: string;
	    shareId?: string;
	    problems: string[];
	    issue: string;
	    next?: string;
	    link?: string;
	    fields: Field[];
	
	    static createFrom(source: any = {}) {
	        return new InHouseRow(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.state = source["state"];
	        this.v5Id = source["v5Id"];
	        this.v5Confirmation = source["v5Confirmation"];
	        this.ocId = source["ocId"];
	        this.ocConfirmation = source["ocConfirmation"];
	        this.room = source["room"];
	        this.arrival = source["arrival"];
	        this.departure = source["departure"];
	        this.shareId = source["shareId"];
	        this.problems = source["problems"];
	        this.issue = source["issue"];
	        this.next = source["next"];
	        this.link = source["link"];
	        this.fields = this.convertValues(source["fields"], Field);
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class LeftOut {
	    kind: string;
	    v5Id: string;
	    file?: string;
	    reason: string;
	
	    static createFrom(source: any = {}) {
	        return new LeftOut(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.kind = source["kind"];
	        this.v5Id = source["v5Id"];
	        this.file = source["file"];
	        this.reason = source["reason"];
	    }
	}

}

export namespace tools {
	
	export class Proposal {
	    at: string;
	    cloud: string;
	    file: string;
	    reason: string;
	    v5: string;
	
	    static createFrom(source: any = {}) {
	        return new Proposal(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.at = source["at"];
	        this.cloud = source["cloud"];
	        this.file = source["file"];
	        this.reason = source["reason"];
	        this.v5 = source["v5"];
	    }
	}
	export class XMLItem {
	    op?: string;
	    from?: string;
	    path: string;
	    to?: string;
	    xml?: string;
	
	    static createFrom(source: any = {}) {
	        return new XMLItem(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.op = source["op"];
	        this.from = source["from"];
	        this.path = source["path"];
	        this.to = source["to"];
	        this.xml = source["xml"];
	    }
	}
	export class XMLChange {
	    at: string;
	    file: string;
	    from: string;
	    id: string;
	    path: string;
	    reason: string;
	    to: string;
	    items?: XMLItem[];
	    full?: boolean;
	
	    static createFrom(source: any = {}) {
	        return new XMLChange(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.at = source["at"];
	        this.file = source["file"];
	        this.from = source["from"];
	        this.id = source["id"];
	        this.path = source["path"];
	        this.reason = source["reason"];
	        this.to = source["to"];
	        this.items = this.convertValues(source["items"], XMLItem);
	        this.full = source["full"];
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}

}

export namespace ui {
	
	export class AISettings {
	    model: string;
	    provider: string;
	    xmlAccess: boolean;
	    xmlFullAccess: boolean;
	
	    static createFrom(source: any = {}) {
	        return new AISettings(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.model = source["model"];
	        this.provider = source["provider"];
	        this.xmlAccess = source["xmlAccess"];
	        this.xmlFullAccess = source["xmlFullAccess"];
	    }
	}
	export class AIStatus {
	    away: boolean;
	    clis: localcli.Found[];
	    cloudReads: string;
	    defaultModel: string;
	    keySet: boolean;
	    model: string;
	    provider: string;
	    session: string;
	    xmlAccess: boolean;
	    xmlFullAccess: boolean;
	
	    static createFrom(source: any = {}) {
	        return new AIStatus(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.away = source["away"];
	        this.clis = this.convertValues(source["clis"], localcli.Found);
	        this.cloudReads = source["cloudReads"];
	        this.defaultModel = source["defaultModel"];
	        this.keySet = source["keySet"];
	        this.model = source["model"];
	        this.provider = source["provider"];
	        this.session = source["session"];
	        this.xmlAccess = source["xmlAccess"];
	        this.xmlFullAccess = source["xmlFullAccess"];
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class AddHotelRequest {
	    confirmId: string;
	    hotelId: string;
	    mappingFrom: string;
	    production: boolean;
	
	    static createFrom(source: any = {}) {
	        return new AddHotelRequest(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.confirmId = source["confirmId"];
	        this.hotelId = source["hotelId"];
	        this.mappingFrom = source["mappingFrom"];
	        this.production = source["production"];
	    }
	}
	export class AvailabilityFiles {
	    report: string;
	    extract: string;
	    roomTypes: string;
	    roomStatus: string;
	    blocks: string;
	
	    static createFrom(source: any = {}) {
	        return new AvailabilityFiles(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.report = source["report"];
	        this.extract = source["extract"];
	        this.roomTypes = source["roomTypes"];
	        this.roomStatus = source["roomStatus"];
	        this.blocks = source["blocks"];
	    }
	}
	export class ChatEntry {
	    error?: string;
	    role: string;
	    steps: agent.Event[];
	    text: string;
	
	    static createFrom(source: any = {}) {
	        return new ChatEntry(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.error = source["error"];
	        this.role = source["role"];
	        this.steps = this.convertValues(source["steps"], agent.Event);
	        this.text = source["text"];
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class ChildAgeNote {
	    v5Id: string;
	    file: string;
	    note: string;
	
	    static createFrom(source: any = {}) {
	        return new ChildAgeNote(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.v5Id = source["v5Id"];
	        this.file = source["file"];
	        this.note = source["note"];
	    }
	}
	export class ChildBuckets {
	    buckets: number[][];
	    loaded: string;
	    amend: boolean;
	    bucketAges: number[];
	    defaultAges: number[];
	    noBucket?: number;
	
	    static createFrom(source: any = {}) {
	        return new ChildBuckets(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.buckets = source["buckets"];
	        this.loaded = source["loaded"];
	        this.amend = source["amend"];
	        this.bucketAges = source["bucketAges"];
	        this.defaultAges = source["defaultAges"];
	        this.noBucket = source["noBucket"];
	    }
	}
	export class Completion {
	    at: string;
	    lastPost?: string;
	    summary: string;
	
	    static createFrom(source: any = {}) {
	        return new Completion(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.at = source["at"];
	        this.lastPost = source["lastPost"];
	        this.summary = source["summary"];
	    }
	}
	export class FailedFile {
	    name: string;
	    folder: string;
	    path: string;
	    steps: string[];
	
	    static createFrom(source: any = {}) {
	        return new FailedFile(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.name = source["name"];
	        this.folder = source["folder"];
	        this.path = source["path"];
	        this.steps = source["steps"];
	    }
	}
	export class Gate {
	    dryRun: boolean;
	    files: number;
	    forced: boolean;
	    reason: string;
	    validated: boolean;
	    store?: string;
	    backup?: string;
	
	    static createFrom(source: any = {}) {
	        return new Gate(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.dryRun = source["dryRun"];
	        this.files = source["files"];
	        this.forced = source["forced"];
	        this.reason = source["reason"];
	        this.validated = source["validated"];
	        this.store = source["store"];
	        this.backup = source["backup"];
	    }
	}
	export class Paths {
	    catalogue: string;
	    env: string;
	    mapping: string;
	    settings: string;
	    store: string;
	    tokens: string;
	
	    static createFrom(source: any = {}) {
	        return new Paths(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.catalogue = source["catalogue"];
	        this.env = source["env"];
	        this.mapping = source["mapping"];
	        this.settings = source["settings"];
	        this.store = source["store"];
	        this.tokens = source["tokens"];
	    }
	}
	export class HotelCard {
	    completed?: Completion;
	    postedSinceComplete: boolean;
	    openSteps: number;
	    env: config.EnvStatus;
	    hotelId: string;
	    key: string;
	    paths: Paths;
	    problem: string;
	    production: boolean;
	    selected: boolean;
	
	    static createFrom(source: any = {}) {
	        return new HotelCard(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.completed = this.convertValues(source["completed"], Completion);
	        this.postedSinceComplete = source["postedSinceComplete"];
	        this.openSteps = source["openSteps"];
	        this.env = this.convertValues(source["env"], config.EnvStatus);
	        this.hotelId = source["hotelId"];
	        this.key = source["key"];
	        this.paths = this.convertValues(source["paths"], Paths);
	        this.problem = source["problem"];
	        this.production = source["production"];
	        this.selected = source["selected"];
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class ImportChange {
	    added: number;
	    changed: number;
	    defaultChanged: boolean;
	    disabledChanged: boolean;
	    file: string;
	    same: number;
	
	    static createFrom(source: any = {}) {
	        return new ImportChange(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.added = source["added"];
	        this.changed = source["changed"];
	        this.defaultChanged = source["defaultChanged"];
	        this.disabledChanged = source["disabledChanged"];
	        this.file = source["file"];
	        this.same = source["same"];
	    }
	}
	export class ImportResult {
	    changes: ImportChange[];
	    files: string[];
	    problems: excelmap.Problem[];
	    warnings: excelmap.Problem[];
	
	    static createFrom(source: any = {}) {
	        return new ImportResult(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.changes = this.convertValues(source["changes"], ImportChange);
	        this.files = source["files"];
	        this.problems = this.convertValues(source["problems"], excelmap.Problem);
	        this.warnings = this.convertValues(source["warnings"], excelmap.Problem);
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class InHouseCSVRow {
	    v5Confirmation: string;
	    v5Id: string;
	    ocConfirmation: string;
	    state: string;
	    ocStatus: string;
	    issue: string;
	
	    static createFrom(source: any = {}) {
	        return new InHouseCSVRow(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.v5Confirmation = source["v5Confirmation"];
	        this.v5Id = source["v5Id"];
	        this.ocConfirmation = source["ocConfirmation"];
	        this.state = source["state"];
	        this.ocStatus = source["ocStatus"];
	        this.issue = source["issue"];
	    }
	}
	export class InHouseView {
	    situation: string;
	    pass: boolean;
	    detail: string;
	    extract: string;
	    readAt?: string;
	    noGuests: boolean;
	    reason?: string;
	    decidedAt?: string;
	    fingerprint?: string;
	    rows: monitor.InHouseRow[];
	
	    static createFrom(source: any = {}) {
	        return new InHouseView(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.situation = source["situation"];
	        this.pass = source["pass"];
	        this.detail = source["detail"];
	        this.extract = source["extract"];
	        this.readAt = source["readAt"];
	        this.noGuests = source["noGuests"];
	        this.reason = source["reason"];
	        this.decidedAt = source["decidedAt"];
	        this.fingerprint = source["fingerprint"];
	        this.rows = this.convertValues(source["rows"], monitor.InHouseRow);
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class LastRun {
	    mode: string;
	    run: string;
	    summary: Record<string, number>;
	
	    static createFrom(source: any = {}) {
	        return new LastRun(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.mode = source["mode"];
	        this.run = source["run"];
	        this.summary = source["summary"];
	    }
	}
	export class LedgerView {
	    kind: string;
	    label: string;
	    situation: string;
	    pass: boolean;
	    detail: string;
	    notUsed: boolean;
	    reason?: string;
	    decidedAt?: string;
	    run?: string;
	    readAt?: string;
	    differences: number;
	    errors: number;
	    leftOut: number;
	    rows: utility.CompareRow[];
	
	    static createFrom(source: any = {}) {
	        return new LedgerView(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.kind = source["kind"];
	        this.label = source["label"];
	        this.situation = source["situation"];
	        this.pass = source["pass"];
	        this.detail = source["detail"];
	        this.notUsed = source["notUsed"];
	        this.reason = source["reason"];
	        this.decidedAt = source["decidedAt"];
	        this.run = source["run"];
	        this.readAt = source["readAt"];
	        this.differences = source["differences"];
	        this.errors = source["errors"];
	        this.leftOut = source["leftOut"];
	        this.rows = this.convertValues(source["rows"], utility.CompareRow);
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class LicenceState {
	    machine: string;
	    open: boolean;
	    reason: string;
	    status?: license.Status;
	    warning: string;
	
	    static createFrom(source: any = {}) {
	        return new LicenceState(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.machine = source["machine"];
	        this.open = source["open"];
	        this.reason = source["reason"];
	        this.status = this.convertValues(source["status"], license.Status);
	        this.warning = source["warning"];
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class LineStatus {
	    key: string;
	    line: number;
	    problem?: string;
	    status: string;
	
	    static createFrom(source: any = {}) {
	        return new LineStatus(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.key = source["key"];
	        this.line = source["line"];
	        this.problem = source["problem"];
	        this.status = source["status"];
	    }
	}
	export class ListsInfo {
	    set: boolean;
	    loadedAt: string;
	    ageMinutes: number;
	    stale: boolean;
	
	    static createFrom(source: any = {}) {
	        return new ListsInfo(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.set = source["set"];
	        this.loadedAt = source["loadedAt"];
	        this.ageMinutes = source["ageMinutes"];
	        this.stale = source["stale"];
	    }
	}
	export class MapState {
	    held: boolean;
	    key: string;
	
	    static createFrom(source: any = {}) {
	        return new MapState(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.held = source["held"];
	        this.key = source["key"];
	    }
	}
	export class MappingDoc {
	    cloud: catalogue.Item[];
	    doc?: mapping.Doc;
	    name: string;
	    note: string;
	    readOnly: boolean;
	
	    static createFrom(source: any = {}) {
	        return new MappingDoc(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.cloud = this.convertValues(source["cloud"], catalogue.Item);
	        this.doc = this.convertValues(source["doc"], mapping.Doc);
	        this.name = source["name"];
	        this.note = source["note"];
	        this.readOnly = source["readOnly"];
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class MappingFile {
	    cloudChecked: boolean;
	    cloudCodes: number;
	    cloudFound: number;
	    conflicts: number;
	    excluded: string[];
	    listed: string[];
	    missing: boolean;
	    name: string;
	    notInCloud: number;
	    optional: boolean;
	    v5Codes: number;
	
	    static createFrom(source: any = {}) {
	        return new MappingFile(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.cloudChecked = source["cloudChecked"];
	        this.cloudCodes = source["cloudCodes"];
	        this.cloudFound = source["cloudFound"];
	        this.conflicts = source["conflicts"];
	        this.excluded = source["excluded"];
	        this.listed = source["listed"];
	        this.missing = source["missing"];
	        this.name = source["name"];
	        this.notInCloud = source["notInCloud"];
	        this.optional = source["optional"];
	        this.v5Codes = source["v5Codes"];
	    }
	}
	export class NotSentLine {
	    line: number;
	    reason: string;
	
	    static createFrom(source: any = {}) {
	        return new NotSentLine(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.line = source["line"];
	        this.reason = source["reason"];
	    }
	}
	export class OpenStepRow {
	    attempt: number;
	    cloudId: string;
	    file: string;
	    folder: string;
	    kind: string;
	    lastTried: string;
	    nextStep: string;
	    reason: string;
	    record: string;
	    status: string;
	    v5Id: string;
	    waitingOn: string;
	
	    static createFrom(source: any = {}) {
	        return new OpenStepRow(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.attempt = source["attempt"];
	        this.cloudId = source["cloudId"];
	        this.file = source["file"];
	        this.folder = source["folder"];
	        this.kind = source["kind"];
	        this.lastTried = source["lastTried"];
	        this.nextStep = source["nextStep"];
	        this.reason = source["reason"];
	        this.record = source["record"];
	        this.status = source["status"];
	        this.v5Id = source["v5Id"];
	        this.waitingOn = source["waitingOn"];
	    }
	}
	export class OpenStepsResult {
	    rows: OpenStepRow[];
	    counts: Record<string, any>;
	    open: number;
	    store: boolean;
	
	    static createFrom(source: any = {}) {
	        return new OpenStepsResult(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.rows = this.convertValues(source["rows"], OpenStepRow);
	        this.counts = source["counts"];
	        this.open = source["open"];
	        this.store = source["store"];
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	
	export class PostChoice {
	    cancellationSync: boolean;
	    arAccounts: boolean;
	    checkIn: boolean;
	    combineShares: boolean;
	
	    static createFrom(source: any = {}) {
	        return new PostChoice(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.cancellationSync = source["cancellationSync"];
	        this.arAccounts = source["arAccounts"];
	        this.checkIn = source["checkIn"];
	        this.combineShares = source["combineShares"];
	    }
	}
	export class PostOptionState {
	    checkIn: boolean;
	    combineShares: boolean;
	    cancellationSync: boolean;
	    arAccounts: boolean;
	
	    static createFrom(source: any = {}) {
	        return new PostOptionState(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.checkIn = source["checkIn"];
	        this.combineShares = source["combineShares"];
	        this.cancellationSync = source["cancellationSync"];
	        this.arAccounts = source["arAccounts"];
	    }
	}
	export class PostState {
	    dryRun?: Record<string, any>;
	    lastPost?: Record<string, any>;
	    done: boolean;
	    postAfterDry: boolean;
	    dryChoice?: PostChoice;
	    unsorted: number;
	
	    static createFrom(source: any = {}) {
	        return new PostState(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.dryRun = source["dryRun"];
	        this.lastPost = source["lastPost"];
	        this.done = source["done"];
	        this.postAfterDry = source["postAfterDry"];
	        this.dryChoice = this.convertValues(source["dryChoice"], PostChoice);
	        this.unsorted = source["unsorted"];
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class PostingSettings {
	    cashierId: number;
	    defaultLanguage: string;
	    defaultPaymentMethod: string;
	    dueOutRatePlanCode: string;
	    migrationPaymentMethod: string;
	    migrationTransactionCode: string;
	    postCardNumbers: boolean;
	    v5IdKeywordType: string;
	    sharerOwnPMSID: boolean;
	
	    static createFrom(source: any = {}) {
	        return new PostingSettings(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.cashierId = source["cashierId"];
	        this.defaultLanguage = source["defaultLanguage"];
	        this.defaultPaymentMethod = source["defaultPaymentMethod"];
	        this.dueOutRatePlanCode = source["dueOutRatePlanCode"];
	        this.migrationPaymentMethod = source["migrationPaymentMethod"];
	        this.migrationTransactionCode = source["migrationTransactionCode"];
	        this.postCardNumbers = source["postCardNumbers"];
	        this.v5IdKeywordType = source["v5IdKeywordType"];
	        this.sharerOwnPMSID = source["sharerOwnPMSID"];
	    }
	}
	export class Result {
	    exitCode: number;
	    log: string[];
	    output?: number[];
	    text?: string;
	    files?: Record<string, string>;
	
	    static createFrom(source: any = {}) {
	        return new Result(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.exitCode = source["exitCode"];
	        this.log = source["log"];
	        this.output = source["output"];
	        this.text = source["text"];
	        this.files = source["files"];
	    }
	}
	export class Recheck {
	    nowReady: LineStatus[];
	    other: LineStatus[];
	    result: Result;
	    stillWaiting: LineStatus[];
	
	    static createFrom(source: any = {}) {
	        return new Recheck(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.nowReady = this.convertValues(source["nowReady"], LineStatus);
	        this.other = this.convertValues(source["other"], LineStatus);
	        this.result = this.convertValues(source["result"], Result);
	        this.stillWaiting = this.convertValues(source["stillWaiting"], LineStatus);
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	
	export class SentBody {
	    body: string;
	    bodyFile: string;
	    cloudId: string;
	    entity: string;
	    httpStatus: string;
	    kept: boolean;
	    method: string;
	    operation: string;
	    path: string;
	    record: string;
	    run: string;
	    sentAt: string;
	    step: string;
	    truncated: boolean;
	
	    static createFrom(source: any = {}) {
	        return new SentBody(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.body = source["body"];
	        this.bodyFile = source["bodyFile"];
	        this.cloudId = source["cloudId"];
	        this.entity = source["entity"];
	        this.httpStatus = source["httpStatus"];
	        this.kept = source["kept"];
	        this.method = source["method"];
	        this.operation = source["operation"];
	        this.path = source["path"];
	        this.record = source["record"];
	        this.run = source["run"];
	        this.sentAt = source["sentAt"];
	        this.step = source["step"];
	        this.truncated = source["truncated"];
	    }
	}
	export class SentBodiesResult {
	    dir: string;
	    incompleteRuns: string[];
	    rows: SentBody[];
	
	    static createFrom(source: any = {}) {
	        return new SentBodiesResult(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.dir = source["dir"];
	        this.incompleteRuns = source["incompleteRuns"];
	        this.rows = this.convertValues(source["rows"], SentBody);
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	
	export class SettingRow {
	    default: string;
	    key: string;
	    set: boolean;
	    value: string;
	
	    static createFrom(source: any = {}) {
	        return new SettingRow(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.default = source["default"];
	        this.key = source["key"];
	        this.set = source["set"];
	        this.value = source["value"];
	    }
	}
	export class SortResult {
	    moved: Record<string, Array<string>>;
	    left: string[];
	    settled: string[];
	
	    static createFrom(source: any = {}) {
	        return new SortResult(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.moved = source["moved"];
	        this.left = source["left"];
	        this.settled = source["settled"];
	    }
	}
	export class StoreState {
	    backup?: string;
	    reason?: string;
	    store?: string;
	
	    static createFrom(source: any = {}) {
	        return new StoreState(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.backup = source["backup"];
	        this.reason = source["reason"];
	        this.store = source["store"];
	    }
	}
	export class UpdateAction {
	    name: string;
	    title: string;
	    file: boolean;
	    columns: string[];
	    group: string;
	    template: update.Column[];
	    screen: string;
	
	    static createFrom(source: any = {}) {
	        return new UpdateAction(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.name = source["name"];
	        this.title = source["title"];
	        this.file = source["file"];
	        this.columns = source["columns"];
	        this.group = source["group"];
	        this.template = this.convertValues(source["template"], update.Column);
	        this.screen = source["screen"];
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class UtilityCard {
	    file: string;
	    kind: string;
	    last?: LastRun;
	    compare?: LastRun;
	    postOpen: boolean;
	    report?: string;
	    waiting: number;
	
	    static createFrom(source: any = {}) {
	        return new UtilityCard(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.file = source["file"];
	        this.kind = source["kind"];
	        this.last = this.convertValues(source["last"], LastRun);
	        this.compare = this.convertValues(source["compare"], LastRun);
	        this.postOpen = source["postOpen"];
	        this.report = source["report"];
	        this.waiting = source["waiting"];
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class VerifyResult {
	    checks: monitor.GateCheck[];
	    leftOut: monitor.LeftOut[];
	    complete: boolean;
	    extract: string;
	    report: string;
	    posted: number;
	    lastPost?: string;
	    completed?: Completion;
	    postedSinceComplete: boolean;
	    log: string[];
	    childAges: ChildAgeNote[];
	    ledgers: LedgerView[];
	    inHouse: InHouseView;
	
	    static createFrom(source: any = {}) {
	        return new VerifyResult(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.checks = this.convertValues(source["checks"], monitor.GateCheck);
	        this.leftOut = this.convertValues(source["leftOut"], monitor.LeftOut);
	        this.complete = source["complete"];
	        this.extract = source["extract"];
	        this.report = source["report"];
	        this.posted = source["posted"];
	        this.lastPost = source["lastPost"];
	        this.completed = this.convertValues(source["completed"], Completion);
	        this.postedSinceComplete = source["postedSinceComplete"];
	        this.log = source["log"];
	        this.childAges = this.convertValues(source["childAges"], ChildAgeNote);
	        this.ledgers = this.convertValues(source["ledgers"], LedgerView);
	        this.inHouse = this.convertValues(source["inHouse"], InHouseView);
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class WaitingLine {
	    key: string;
	    line: number;
	
	    static createFrom(source: any = {}) {
	        return new WaitingLine(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.key = source["key"];
	        this.line = source["line"];
	    }
	}

}

export namespace update {
	
	export class Column {
	    aliases?: string[];
	    example: string;
	    help: string;
	    mapping?: string;
	    name: string;
	    required: boolean;
	
	    static createFrom(source: any = {}) {
	        return new Column(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.aliases = source["aliases"];
	        this.example = source["example"];
	        this.help = source["help"];
	        this.mapping = source["mapping"];
	        this.name = source["name"];
	        this.required = source["required"];
	    }
	}

}

export namespace utility {
	
	export class CompareRow {
	    account?: string;
	    cloud?: string;
	    cloudId?: string;
	    csv?: string;
	    date?: string;
	    key: string;
	    lines?: number[];
	    page?: number;
	    problem?: string;
	    report?: string;
	    status: string;
	
	    static createFrom(source: any = {}) {
	        return new CompareRow(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.account = source["account"];
	        this.cloud = source["cloud"];
	        this.cloudId = source["cloudId"];
	        this.csv = source["csv"];
	        this.date = source["date"];
	        this.key = source["key"];
	        this.lines = source["lines"];
	        this.page = source["page"];
	        this.problem = source["problem"];
	        this.report = source["report"];
	        this.status = source["status"];
	    }
	}

}

