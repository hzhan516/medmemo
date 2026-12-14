export namespace auth {
	
	export class CLIDetectResult {
	    provider_type: string;
	    detected: boolean;
	    credential_path: string;
	    logged_in: boolean;
	    error?: string;
	
	    static createFrom(source: any = {}) {
	        return new CLIDetectResult(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.provider_type = source["provider_type"];
	        this.detected = source["detected"];
	        this.credential_path = source["credential_path"];
	        this.logged_in = source["logged_in"];
	        this.error = source["error"];
	    }
	}

}

export namespace entity {
	
	export class VersionNote {
	    version: string;
	    title: string;
	    features: string[];
	    fixes: string[];
	
	    static createFrom(source: any = {}) {
	        return new VersionNote(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.version = source["version"];
	        this.title = source["title"];
	        this.features = source["features"];
	        this.fixes = source["fixes"];
	    }
	}

}

export namespace feedback {
	
	export class SystemInfo {
	    app_version: string;
	    go_version: string;
	    os: string;
	    arch: string;
	    build_time?: string;
	
	    static createFrom(source: any = {}) {
	        return new SystemInfo(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.app_version = source["app_version"];
	        this.go_version = source["go_version"];
	        this.os = source["os"];
	        this.arch = source["arch"];
	        this.build_time = source["build_time"];
	    }
	}

}

export namespace main {
	export class OptionalModelStatus {
	    id: string;
	    enabled: boolean;
	    installed: boolean;
	    ready: boolean;
	    downloading: boolean;
	    done_bytes: number;
	    total_bytes: number;
	    error: string;
	
	    static createFrom(source: any = {}) {
	        return new OptionalModelStatus(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.enabled = source["enabled"];
	        this.installed = source["installed"];
	        this.ready = source["ready"];
	        this.downloading = source["downloading"];
	        this.done_bytes = source["done_bytes"];
	        this.total_bytes = source["total_bytes"];
	        this.error = source["error"];
	    }
	}
	
	export class AuthMethodDetectStatus {
	    method: string;
	    available: boolean;
	    connected: boolean;
	    tier: number;
	    provider_type?: string;
	    detail?: string;
	    error?: string;
	
	    static createFrom(source: any = {}) {
	        return new AuthMethodDetectStatus(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.method = source["method"];
	        this.available = source["available"];
	        this.connected = source["connected"];
	        this.tier = source["tier"];
	        this.provider_type = source["provider_type"];
	        this.detail = source["detail"];
	        this.error = source["error"];
	    }
	}
	export class AuthDetectResult {
	    results: AuthMethodDetectStatus[];
	    recommended: string;
	    all_unavailable: boolean;
	
	    static createFrom(source: any = {}) {
	        return new AuthDetectResult(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.results = this.convertValues(source["results"], AuthMethodDetectStatus);
	        this.recommended = source["recommended"];
	        this.all_unavailable = source["all_unavailable"];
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
	
	export class CompressSessionRequest {
	    conversationId: string;
	    providerId: string;
	    modelId: string;
	    strategy: string;
	    anchorCount: number;
	    recentCount: number;
	
	    static createFrom(source: any = {}) {
	        return new CompressSessionRequest(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.conversationId = source["conversationId"];
	        this.providerId = source["providerId"];
	        this.modelId = source["modelId"];
	        this.strategy = source["strategy"];
	        this.anchorCount = source["anchorCount"];
	        this.recentCount = source["recentCount"];
	    }
	}
	export class CompressionSettings {
	    useModel: boolean;
	    providerId: string;
	    modelId: string;
	    anchorCount: number;
	    recentCount: number;

	    static createFrom(source: any = {}) {
	        return new CompressionSettings(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.useModel = source["useModel"];
	        this.providerId = source["providerId"];
	        this.modelId = source["modelId"];
	        this.anchorCount = source["anchorCount"];
	        this.recentCount = source["recentCount"];
	    }
	}
	export class ContextUsageResponse {
	    usedTokens: number;
	    maxTokens: number;
	    ratio: number;
	    approximate: boolean;
	
	    static createFrom(source: any = {}) {
	        return new ContextUsageResponse(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.usedTokens = source["usedTokens"];
	        this.maxTokens = source["maxTokens"];
	        this.ratio = source["ratio"];
	        this.approximate = source["approximate"];
	    }
	}
	export class ConversationSummary {
	    id: string;
	    title: string;
	    updated_at: string;
	    deleted_at: string;
	
	    static createFrom(source: any = {}) {
	        return new ConversationSummary(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.title = source["title"];
	        this.updated_at = source["updated_at"];
	        this.deleted_at = source["deleted_at"];
	    }
	}
	export class DeviceFlowStartResponse {
	    user_code: string;
	    verification_uri: string;
	    device_code: string;
	    expires_in: number;
	    interval: number;
	    redirect_uri?: string;
	
	    static createFrom(source: any = {}) {
	        return new DeviceFlowStartResponse(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.user_code = source["user_code"];
	        this.verification_uri = source["verification_uri"];
	        this.device_code = source["device_code"];
	        this.expires_in = source["expires_in"];
	        this.interval = source["interval"];
	        this.redirect_uri = source["redirect_uri"];
	    }
	}
	export class DeviceFlowStatusResponse {
	    device_code: string;
	    provider_type: string;
	    status: string;
	    error?: string;
	    provider_id?: string;
	    provider_name?: string;
	
	    static createFrom(source: any = {}) {
	        return new DeviceFlowStatusResponse(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.device_code = source["device_code"];
	        this.provider_type = source["provider_type"];
	        this.status = source["status"];
	        this.error = source["error"];
	        this.provider_id = source["provider_id"];
	        this.provider_name = source["provider_name"];
	    }
	}
	export class DisclaimerStatus {
	    required: boolean;
	    text: string;
	    version: string;
	
	    static createFrom(source: any = {}) {
	        return new DisclaimerStatus(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.required = source["required"];
	        this.text = source["text"];
	        this.version = source["version"];
	    }
	}
	export class DownloadUpdateRequest {
	    version: string;
	
	    static createFrom(source: any = {}) {
	        return new DownloadUpdateRequest(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.version = source["version"];
	    }
	}
	export class EmergencyResult {
	    level: string;
	    message: string;
	    action: string;
	
	    static createFrom(source: any = {}) {
	        return new EmergencyResult(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.level = source["level"];
	        this.message = source["message"];
	        this.action = source["action"];
	    }
	}
	export class EstimateContextUsageRequest {
	    conversationId: string;
	    messages: models.Message[];
	    providerId: string;
	    modelId: string;
	    assembledPrompt?: models.Message[];
	
	    static createFrom(source: any = {}) {
	        return new EstimateContextUsageRequest(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.conversationId = source["conversationId"];
	        this.messages = this.convertValues(source["messages"], models.Message);
	        this.providerId = source["providerId"];
	        this.modelId = source["modelId"];
	        this.assembledPrompt = this.convertValues(source["assembledPrompt"], models.Message);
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
	export class HealthResultResponse {
	    provider_id: string;
	    status: string;
	    latency_ms: number;
	    checked_at: string;
	    error?: string;
	
	    static createFrom(source: any = {}) {
	        return new HealthResultResponse(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.provider_id = source["provider_id"];
	        this.status = source["status"];
	        this.latency_ms = source["latency_ms"];
	        this.checked_at = source["checked_at"];
	        this.error = source["error"];
	    }
	}
	export class ImportKnowledgeResponse {
	    job_id: string;
	    file_name: string;
	    status: string;
	    total: number;
	    processed: number;
	    error?: string;
	
	    static createFrom(source: any = {}) {
	        return new ImportKnowledgeResponse(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.job_id = source["job_id"];
	        this.file_name = source["file_name"];
	        this.status = source["status"];
	        this.total = source["total"];
	        this.processed = source["processed"];
	        this.error = source["error"];
	    }
	}
	export class KnowledgeHitDTO {
	    document_id: string;
	    chunk_id: string;
	    title: string;
	    snippet: string;
	
	    static createFrom(source: any = {}) {
	        return new KnowledgeHitDTO(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.document_id = source["document_id"];
	        this.chunk_id = source["chunk_id"];
	        this.title = source["title"];
	        this.snippet = source["snippet"];
	    }
	}
	export class KnowledgeSnapshotDTO {
	    id: string;
	    note: string;
	    documents: number;
	    created_at: number;
	
	    static createFrom(source: any = {}) {
	        return new KnowledgeSnapshotDTO(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.note = source["note"];
	        this.documents = source["documents"];
	        this.created_at = source["created_at"];
	    }
	}
	export class KnowledgeDocumentDTO {
	    id: string;
	    title: string;
	    source: string;
	    citation: string;
	    url: string;
	    language: string;
	    checksum: string;
	    created_at: number;
	    updated_at: number;
	
	    static createFrom(source: any = {}) {
	        return new KnowledgeDocumentDTO(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.title = source["title"];
	        this.source = source["source"];
	        this.citation = source["citation"];
	        this.url = source["url"];
	        this.language = source["language"];
	        this.checksum = source["checksum"];
	        this.created_at = source["created_at"];
	        this.updated_at = source["updated_at"];
	    }
	}
	export class MemoryEdit {
	    subject: string;
	    predicate: string;
	    object: string;
	    confidence: number;
	    fact_type: string;
	
	    static createFrom(source: any = {}) {
	        return new MemoryEdit(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.subject = source["subject"];
	        this.predicate = source["predicate"];
	        this.object = source["object"];
	        this.confidence = source["confidence"];
	        this.fact_type = source["fact_type"];
	    }
	}
	export class MemoryQuery {
	    status: string;
	    fact_type: string;
	    sort_by: string;
	    limit: number;
	    offset: number;
	
	    static createFrom(source: any = {}) {
	        return new MemoryQuery(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.status = source["status"];
	        this.fact_type = source["fact_type"];
	        this.sort_by = source["sort_by"];
	        this.limit = source["limit"];
	        this.offset = source["offset"];
	    }
	}
	export class MemorySource {
	    conversation_id: string;
	    content: string;
	    said_at: number;
	
	    static createFrom(source: any = {}) {
	        return new MemorySource(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.conversation_id = source["conversation_id"];
	        this.content = source["content"];
	        this.said_at = source["said_at"];
	    }
	}
	export class MemoryVersion {
	    subject: string;
	    predicate: string;
	    object: string;
	    confidence: number;
	    fact_type: string;
	    replaced_at: number;
	
	    static createFrom(source: any = {}) {
	        return new MemoryVersion(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.subject = source["subject"];
	        this.predicate = source["predicate"];
	        this.object = source["object"];
	        this.confidence = source["confidence"];
	        this.fact_type = source["fact_type"];
	        this.replaced_at = source["replaced_at"];
	    }
	}
	export class MemoryItem {
	    fact_id: string;
	    subject: string;
	    predicate: string;
	    object: string;
	    confidence: number;
	    status: string;
	    is_sensitive: boolean;
	    created_at: number;
	    fact_type: string;
	
	    static createFrom(source: any = {}) {
	        return new MemoryItem(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.fact_id = source["fact_id"];
	        this.subject = source["subject"];
	        this.predicate = source["predicate"];
	        this.object = source["object"];
	        this.confidence = source["confidence"];
	        this.status = source["status"];
	        this.is_sensitive = source["is_sensitive"];
	        this.created_at = source["created_at"];
	        this.fact_type = source["fact_type"];
	    }
	}
	export class MemoryStats {
	    total: number;
	    approved: number;
	    rejected: number;
	    pending: number;
	    failed: number;
	
	    static createFrom(source: any = {}) {
	        return new MemoryStats(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.total = source["total"];
	        this.approved = source["approved"];
	        this.rejected = source["rejected"];
	        this.pending = source["pending"];
	        this.failed = source["failed"];
	    }
	}
	export class MessageResponse {
	    id: string;
	    role: string;
	    content: string;
	    timestamp: string;
	    prompt_tokens: number;
	    completion_tokens: number;
	    total_tokens: number;
	    confidence?: Record<string, any>;
	
	    static createFrom(source: any = {}) {
	        return new MessageResponse(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.role = source["role"];
	        this.content = source["content"];
	        this.timestamp = source["timestamp"];
	        this.prompt_tokens = source["prompt_tokens"];
	        this.completion_tokens = source["completion_tokens"];
	        this.total_tokens = source["total_tokens"];
	        this.confidence = source["confidence"];
	    }
	}
	export class ModelInfo {
	    id: string;
	    name: string;
	    provider: string;
	
	    static createFrom(source: any = {}) {
	        return new ModelInfo(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.name = source["name"];
	        this.provider = source["provider"];
	    }
	}
	export class OAuthDeviceFlowProviderInfo {
	    provider_type: string;
	    name: string;
	    available: boolean;
	    configured: boolean;
	    detail: string;
	
	    static createFrom(source: any = {}) {
	        return new OAuthDeviceFlowProviderInfo(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.provider_type = source["provider_type"];
	        this.name = source["name"];
	        this.available = source["available"];
	        this.configured = source["configured"];
	        this.detail = source["detail"];
	    }
	}
	export class OllamaDetectResult {
	    installed: boolean;
	    running: boolean;
	    has_smollm2: boolean;
	    install_guide?: string;
	    server_starting?: boolean;
	    pull_progress?: string;
	
	    static createFrom(source: any = {}) {
	        return new OllamaDetectResult(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.installed = source["installed"];
	        this.running = source["running"];
	        this.has_smollm2 = source["has_smollm2"];
	        this.install_guide = source["install_guide"];
	        this.server_starting = source["server_starting"];
	        this.pull_progress = source["pull_progress"];
	    }
	}
	export class ResolveFactRequest {
	    conversation_id: string;
	    fact_id: string;
	    choice: string;
	    value: string;
	    observed_date: string;

	    static createFrom(source: any = {}) {
	        return new ResolveFactRequest(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.conversation_id = source["conversation_id"];
	        this.fact_id = source["fact_id"];
	        this.choice = source["choice"];
	        this.value = source["value"];
	        this.observed_date = source["observed_date"];
	    }
	}
	export class SendMessageRequest {
	    conversation_id: string;
	    messages: models.Message[];
	    model: string;
	    provider_id: string;
	    ai_message_id: string;
	    approval_token: string;
	
	    static createFrom(source: any = {}) {
	        return new SendMessageRequest(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.conversation_id = source["conversation_id"];
	        this.messages = this.convertValues(source["messages"], models.Message);
	        this.model = source["model"];
	        this.provider_id = source["provider_id"];
	        this.ai_message_id = source["ai_message_id"];
	        this.approval_token = source["approval_token"];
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
	export class SendMessageResponse {
	    reply: string;
	    confidence_result: Record<string, any>;
	    warnings: string[];
	
	    static createFrom(source: any = {}) {
	        return new SendMessageResponse(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.reply = source["reply"];
	        this.confidence_result = source["confidence_result"];
	        this.warnings = source["warnings"];
	    }
	}
	export class TestAPIKeyResult {
	    valid: boolean;
	    message: string;
	    models?: string[];
	
	    static createFrom(source: any = {}) {
	        return new TestAPIKeyResult(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.valid = source["valid"];
	        this.message = source["message"];
	        this.models = source["models"];
	    }
	}
	export class UpdateInfoResponse {
	    version: string;
	    display_version: string;
	    name: string;
	    body: string;
	    published_at: string;
	    mandatory: boolean;
	    channel: string;
	    prerelease: boolean;
	    prerelease_label: string;
	    build_number: string;
	
	    static createFrom(source: any = {}) {
	        return new UpdateInfoResponse(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.version = source["version"];
	        this.display_version = source["display_version"];
	        this.name = source["name"];
	        this.body = source["body"];
	        this.published_at = source["published_at"];
	        this.mandatory = source["mandatory"];
	        this.channel = source["channel"];
	        this.prerelease = source["prerelease"];
	        this.prerelease_label = source["prerelease_label"];
	        this.build_number = source["build_number"];
	    }
	}
	export class UpdateSettingsResponse {
	    check_enabled: boolean;
	    channel: string;
	    skip_version: string;
	
	    static createFrom(source: any = {}) {
	        return new UpdateSettingsResponse(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.check_enabled = source["check_enabled"];
	        this.channel = source["channel"];
	        this.skip_version = source["skip_version"];
	    }
	}
	export class VersionInfoResponse {
	    version: string;
	    display_version: string;
	    build_number: string;
	    channel: string;
	    prerelease_label: string;
	    prerelease: boolean;
	
	    static createFrom(source: any = {}) {
	        return new VersionInfoResponse(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.version = source["version"];
	        this.display_version = source["display_version"];
	        this.build_number = source["build_number"];
	        this.channel = source["channel"];
	        this.prerelease_label = source["prerelease_label"];
	        this.prerelease = source["prerelease"];
	    }
	}

}

export namespace models {
	
	export class AuthParams {
	    api_key?: string;
	    cli_credential_path?: string;
	    oauth_client_id?: string;
	    oauth_auth_url?: string;
	    oauth_token_url?: string;
	    oauth_expires_at?: number;
	    gcp_project_id?: string;
	    gcp_region?: string;
	    sa_json?: string;
	
	    static createFrom(source: any = {}) {
	        return new AuthParams(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.api_key = source["api_key"];
	        this.cli_credential_path = source["cli_credential_path"];
	        this.oauth_client_id = source["oauth_client_id"];
	        this.oauth_auth_url = source["oauth_auth_url"];
	        this.oauth_token_url = source["oauth_token_url"];
	        this.oauth_expires_at = source["oauth_expires_at"];
	        this.gcp_project_id = source["gcp_project_id"];
	        this.gcp_region = source["gcp_region"];
	        this.sa_json = source["sa_json"];
	    }
	}
	export class Message {
	    role: string;
	    content: string;
	
	    static createFrom(source: any = {}) {
	        return new Message(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.role = source["role"];
	        this.content = source["content"];
	    }
	}
	export class ProviderModel {
	    id: string;
	    name: string;
	    enabled: boolean;
	    maxContextLength?: number;
	
	    static createFrom(source: any = {}) {
	        return new ProviderModel(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.name = source["name"];
	        this.enabled = source["enabled"];
	        this.maxContextLength = source["maxContextLength"];
	    }
	}
	export class ProviderConfig {
	    id: string;
	    name: string;
	    apiHost: string;
	    apiKey?: string;
	    modelId: string;
	    models: ProviderModel[];
	    temperature: number;
	    timeoutMs: number;
	    maxRetries: number;
	    maxTokens: number;
	    group: string;
	    enabled: boolean;
	    sortOrder: number;
	    createdAt: number;
	    updatedAt: number;
	    auth_method: string;
	    auth_params: AuthParams;
	
	    static createFrom(source: any = {}) {
	        return new ProviderConfig(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.name = source["name"];
	        this.apiHost = source["apiHost"];
	        this.apiKey = source["apiKey"];
	        this.modelId = source["modelId"];
	        this.models = this.convertValues(source["models"], ProviderModel);
	        this.temperature = source["temperature"];
	        this.timeoutMs = source["timeoutMs"];
	        this.maxRetries = source["maxRetries"];
	        this.maxTokens = source["maxTokens"];
	        this.group = source["group"];
	        this.enabled = source["enabled"];
	        this.sortOrder = source["sortOrder"];
	        this.createdAt = source["createdAt"];
	        this.updatedAt = source["updatedAt"];
	        this.auth_method = source["auth_method"];
	        this.auth_params = this.convertValues(source["auth_params"], AuthParams);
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

