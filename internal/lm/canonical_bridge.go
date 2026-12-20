// Native ABI adaptation for compiled Core policy.
package lm

func lm_finish_usage(value map[string]any) map[string]any {
	return unwrapCanonical(CanonicalFinishUsage(value))
}
func lm_prepare_credential(value map[string]any) map[string]any {
	return unwrapCanonical(CanonicalPrepareCredential(value))
}
func lm_prepare_file_upload_request(value map[string]any) map[string]any {
	return unwrapCanonical(CanonicalPrepareFileUploadRequest(value))
}
func unwrapCanonical[T any](result lmResult[T]) T {
	if result.Failure != nil {
		panic(&ValidationError{Type: result.Failure.Type, Message: result.Failure.Message})
	}
	return result.Value
}

// Convert the pinned numeric table into typed data once. Selection remains IR.
var canonicalEffortBudgets = func() []EffortBudget {
	out := []EffortBudget{}
	for _, raw := range *rt_rows("effort_budgets") {
		row := rt_as_object(raw)
		out = append(out, EffortBudget{Effort: rt_field(row, "effort"), Budget: unwrapCanonical(lmJSONInteger(rt_read(row, "budget", 0)))})
	}
	return out
}()

func lm_present(value map[string]any, key string) bool {
	return unwrapCanonical(CanonicalPresent(value, key))
}
func lm_finish_cache_config(value map[string]any) map[string]any {
	return unwrapCanonical(CanonicalFinishCacheConfig(value))
}
func lm_prepare_cache_config(value map[string]any) map[string]any {
	return unwrapCanonical(CanonicalPrepareCacheConfig(value))
}
func lm_finish_tool_choice(value map[string]any) map[string]any {
	return unwrapCanonical(CanonicalFinishToolChoice(value))
}
func lm_prepare_reasoning(value map[string]any) map[string]any {
	return unwrapCanonical(CanonicalPrepareReasoning(value, canonicalEffortBudgets))
}
func lm_finish_config(value map[string]any) map[string]any {
	return unwrapCanonical(CanonicalFinishConfig(value))
}
func lm_prepare_tool_choice(value map[string]any) map[string]any {
	return unwrapCanonical(CanonicalPrepareToolChoice(value))
}
func lm_prepare_adaptations(value map[string]any) map[string]any {
	return unwrapCanonical(CanonicalPrepareAdaptations(value))
}
func lm_prepare_constructor_reasoning(value map[string]any) map[string]any {
	return unwrapCanonical(CanonicalPrepareConstructorReasoning(value))
}
func lm_unique_tool_names(tools *[]any) *[]any {
	names := unwrapCanonical(CanonicalUniqueToolNames(*tools))
	out := make([]any, len(names))
	for i, name := range names {
		out[i] = name
	}
	return &out
}

func lm_prepare_pricing_tier(value map[string]any) map[string]any {
	return unwrapCanonical(CanonicalPreparePricingTier(value))
}

func lm_prepare_inference_pricing(value map[string]any) map[string]any {
	return unwrapCanonical(CanonicalPrepareInferencePricing(value))
}

func lm_finish_inference_pricing(value map[string]any) map[string]any {
	return unwrapCanonical(CanonicalFinishInferencePricing(value))
}

func lm_prepare_inference_model_info(value map[string]any) map[string]any {
	return unwrapCanonical(CanonicalPrepareInferenceModelInfo(value))
}

func lm_prepare_model_info(value map[string]any) map[string]any {
	return unwrapCanonical(CanonicalPrepareModelInfo(value))
}

func lm_finish_batch_request(value map[string]any) map[string]any {
	return unwrapCanonical(CanonicalFinishBatchRequest(value))
}

func lm_prepare_batch_entry(value map[string]any) map[string]any {
	return unwrapCanonical(CanonicalPrepareBatchEntry(value))
}

func lm_finish_batch_entry(value map[string]any) map[string]any {
	return unwrapCanonical(CanonicalFinishBatchEntry(value))
}

func lm_prepare_cached_prefix(value map[string]any) map[string]any {
	return unwrapCanonical(CanonicalPrepareCachedPrefix(value))
}

func lm_finish_cached_prefix(value map[string]any) map[string]any {
	return unwrapCanonical(CanonicalFinishCachedPrefix(value))
}

func lm_finish_image_request(value map[string]any) map[string]any {
	return unwrapCanonical(CanonicalFinishImageRequest(value))
}

func lm_finish_image_response(value map[string]any) map[string]any {
	return unwrapCanonical(CanonicalFinishImageResponse(value))
}

func lm_finish_speech_response(value map[string]any) map[string]any {
	return unwrapCanonical(CanonicalFinishSpeechResponse(value))
}

func lm_prepare_generation_response(value map[string]any) map[string]any {
	return unwrapCanonical(CanonicalPrepareGenerationResponse(value))
}

func lm_model_sequence(value any) *[]any {
	out := unwrapCanonical(CanonicalModelSequence(value))
	return &out
}

var canonicalRateLimitHeaders = routingStringMap(rt_table("rate_limit_headers"))

func lm_normalize_probabilities(value any) map[string]any {
	return unwrapCanonical(CanonicalNormalizeProbabilities(value))
}
func lm_prepare_data_part(value map[string]any) map[string]any {
	return unwrapCanonical(CanonicalPrepareDataPart(value))
}
func lm_finish_data_part(value map[string]any) map[string]any {
	return unwrapCanonical(CanonicalFinishDataPart(value))
}
func lm_finish_citation_part(value map[string]any) map[string]any {
	return unwrapCanonical(CanonicalFinishCitationPart(value))
}
func lm_media_path(value any) string { return unwrapCanonical(CanonicalMediaPath(value)) }
func lm_prepare_media_part(value map[string]any) map[string]any {
	return unwrapCanonical(CanonicalPrepareMediaPart(value))
}
func lm_finish_media_part(value map[string]any) map[string]any {
	return unwrapCanonical(CanonicalFinishMediaPart(value))
}
func lm_textify_parts(value any) *[]any {
	out := unwrapCanonical(CanonicalTextifyParts(value))
	return &out
}
func lm_prepare_tool_result(value map[string]any) map[string]any {
	return unwrapCanonical(CanonicalPrepareToolResult(value))
}
func lm_finish_tool_result(value map[string]any) map[string]any {
	return unwrapCanonical(CanonicalFinishToolResult(value))
}
func lm_prepare_message(value map[string]any) map[string]any {
	return unwrapCanonical(CanonicalPrepareMessage(value))
}
func lm_finish_message(value map[string]any) map[string]any {
	return unwrapCanonical(CanonicalFinishMessage(value))
}
func lm_prepare_refusal(value map[string]any) map[string]any {
	return unwrapCanonical(CanonicalPrepareRefusal(value))
}
func lm_prepare_request(value map[string]any) map[string]any {
	return unwrapCanonical(CanonicalPrepareRequest(value))
}
func lm_finish_request(value map[string]any) map[string]any {
	return unwrapCanonical(CanonicalFinishRequest(value))
}
func lm_prepare_response(value map[string]any) map[string]any {
	return unwrapCanonical(CanonicalPrepareResponse(value))
}
func lm_finish_response_with_data(value map[string]any) map[string]any {
	return unwrapCanonical(CanonicalFinishResponseWithData(value))
}
func lm_finish_response(value map[string]any) map[string]any {
	return unwrapCanonical(CanonicalFinishResponse(value))
}
func lm_normalize_http_response(value any) map[string]any {
	return unwrapCanonical(CanonicalNormalizeHttpResponse(value, canonicalRateLimitHeaders))
}
func lm_prepare_error_detail(value map[string]any) map[string]any {
	return unwrapCanonical(CanonicalPrepareErrorDetail(value, canonicalRateLimitHeaders))
}
func lm_finish_media_delta(value map[string]any) map[string]any {
	return unwrapCanonical(CanonicalFinishMediaDelta(value))
}
func lm_prepare_stream_end(value map[string]any) map[string]any {
	return unwrapCanonical(CanonicalPrepareStreamEnd(value))
}
func lm_prepare_live_config(value map[string]any) map[string]any {
	return unwrapCanonical(CanonicalPrepareLiveConfig(value))
}
func lm_finish_live_config(value map[string]any) map[string]any {
	return unwrapCanonical(CanonicalFinishLiveConfig(value))
}
func lm_finish_live_turn(value map[string]any) map[string]any {
	return unwrapCanonical(CanonicalFinishLiveTurn(value))
}
func lm_finish_live_media(value map[string]any) map[string]any {
	return unwrapCanonical(CanonicalFinishLiveMedia(value))
}
func lm_prepare_live_usage(value map[string]any) map[string]any {
	return unwrapCanonical(CanonicalPrepareLiveUsage(value))
}
func lm_prepare_system(value any) any { return unwrapCanonical(CanonicalPrepareSystem(value)) }
func lm_finish_system_part(value map[string]any) map[string]any {
	return unwrapCanonical(CanonicalFinishSystemPart(value))
}

func canonicalStringRows(name string) []string {
	out := []string{}
	for _, value := range *rt_rows(name) {
		out = append(out, unwrapCanonical(lmJSONString(value)))
	}
	return out
}

var canonicalBatchTerminalStatuses = canonicalStringRows("batch_terminal_statuses")
var canonicalVideoTerminalStatuses = canonicalStringRows("video_terminal_statuses")

func lm_continuation_state_fields(value map[string]any) map[string]any {
	return unwrapCanonical(CanonicalContinuationStateFields(value))
}
func lm_reasoning_is_off(value map[string]any) bool {
	return unwrapCanonical(CanonicalReasoningIsOff(value))
}
func lm_file_ready(value map[string]any) bool { return unwrapCanonical(CanonicalFileReady(value)) }
func lm_batch_entry_ok(value map[string]any) bool {
	return unwrapCanonical(CanonicalBatchEntryOk(value))
}
func lm_batch_job_done(value map[string]any) bool {
	return unwrapCanonical(CanonicalBatchJobDone(value, canonicalBatchTerminalStatuses))
}
func lm_video_job_done(value map[string]any) bool {
	return unwrapCanonical(CanonicalVideoJobDone(value, canonicalVideoTerminalStatuses))
}

func lm_projection_message_text(v0 map[string]any) any {
	return unwrapCanonical(CanonicalProjectionMessageText(v0))
}
func lm_projection_response_text(v0 map[string]any) any {
	return unwrapCanonical(CanonicalProjectionResponseText(v0))
}
func lm_projection_parts(v0 map[string]any, v1 string) *[]any {
	out := unwrapCanonical(CanonicalProjectionParts(v0, v1))
	return &out
}
func lm_projection_message_positions(v0 map[string]any, v1 any) *[]any {
	out := unwrapCanonical(CanonicalProjectionMessagePositions(v0, v1))
	return &out
}
func lm_projection_first_position(v0 *[]any) any {
	return unwrapCanonical(CanonicalProjectionFirstPosition(*v0))
}
func lm_projection_json_result(v0 map[string]any) map[string]any {
	return unwrapCanonical(CanonicalProjectionJsonResult(v0))
}
func lm_projection_prepare_defaults(v0 any) any {
	return unwrapCanonical(CanonicalProjectionPrepareDefaults(v0))
}
func lm_projection_parse_json(v0 map[string]any, v1 any) map[string]any {
	return unwrapCanonical(CanonicalProjectionParseJson(v0, v1))
}
func lm_projection_response_json(v0 map[string]any) map[string]any {
	return unwrapCanonical(CanonicalProjectionResponseJson(v0))
}
func lm_projection_first_data(v0 map[string]any) map[string]any {
	return unwrapCanonical(CanonicalProjectionFirstData(v0))
}
func lm_projection_response_data(v0 map[string]any) map[string]any {
	return unwrapCanonical(CanonicalProjectionResponseData(v0))
}
func lm_projection_response_probabilities(v0 map[string]any) map[string]any {
	return unwrapCanonical(CanonicalProjectionResponseProbabilities(v0))
}
func lm_projection_response_method(v0 map[string]any) map[string]any {
	return unwrapCanonical(CanonicalProjectionResponseMethod(v0))
}

// Temporary ABI adapters for schema functions generated exclusively by v2.
func lm_serde_audio_format(value any) map[string]any {
	return unwrapCanonical(SchemaSerdeAudioFormat(value))
}
func lm_preflight_audio_format(value any) map[string]any {
	return unwrapCanonical(SchemaPreflightAudioFormat(value))
}
func lm_construct_audio_format(value any) map[string]any {
	return unwrapCanonical(SchemaConstructAudioFormat(value))
}
func lm_serialize_audio_format(value any) map[string]any {
	return unwrapCanonical(SchemaSerializeAudioFormat(value))
}
func lm_read_audio_format(value any) map[string]any {
	return unwrapCanonical(SchemaReadAudioFormat(value))
}
func lm_retain_audio_format(value map[string]any, source any) map[string]any {
	return unwrapCanonical(SchemaRetainAudioFormat(value, source))
}
func lm_serde_continuation_state(value any) map[string]any {
	return unwrapCanonical(SchemaSerdeContinuationState(value))
}
func lm_preflight_continuation_state(value any) map[string]any {
	return unwrapCanonical(SchemaPreflightContinuationState(value))
}
func lm_construct_continuation_state(value any) map[string]any {
	return unwrapCanonical(SchemaConstructContinuationState(value))
}
func lm_serialize_continuation_state(value any) map[string]any {
	return unwrapCanonical(SchemaSerializeContinuationState(value))
}
func lm_read_continuation_state(value any) map[string]any {
	return unwrapCanonical(SchemaReadContinuationState(value))
}
func lm_retain_continuation_state(value map[string]any, source any) map[string]any {
	return unwrapCanonical(SchemaRetainContinuationState(value, source))
}
func lm_serde_builtin_tool(value any) map[string]any {
	return unwrapCanonical(SchemaSerdeBuiltinTool(value))
}
func lm_preflight_builtin_tool(value any) map[string]any {
	return unwrapCanonical(SchemaPreflightBuiltinTool(value))
}
func lm_construct_builtin_tool(value any) map[string]any {
	return unwrapCanonical(SchemaConstructBuiltinTool(value))
}
func lm_serialize_builtin_tool(value any) map[string]any {
	return unwrapCanonical(SchemaSerializeBuiltinTool(value))
}
func lm_read_builtin_tool(value any) map[string]any {
	return unwrapCanonical(SchemaReadBuiltinTool(value))
}
func lm_retain_builtin_tool(value map[string]any, source any) map[string]any {
	return unwrapCanonical(SchemaRetainBuiltinTool(value, source))
}
func lm_serde_text_part(value any) map[string]any { return unwrapCanonical(SchemaSerdeTextPart(value)) }
func lm_preflight_text_part(value any) map[string]any {
	return unwrapCanonical(SchemaPreflightTextPart(value))
}
func lm_construct_text_part(value any) map[string]any {
	return unwrapCanonical(SchemaConstructTextPart(value))
}
func lm_serialize_text_part(value any) map[string]any {
	return unwrapCanonical(SchemaSerializeTextPart(value))
}
func lm_read_text_part(value any) map[string]any { return unwrapCanonical(SchemaReadTextPart(value)) }
func lm_retain_text_part(value map[string]any, source any) map[string]any {
	return unwrapCanonical(SchemaRetainTextPart(value, source))
}
func lm_serde_thinking_part(value any) map[string]any {
	return unwrapCanonical(SchemaSerdeThinkingPart(value))
}
func lm_preflight_thinking_part(value any) map[string]any {
	return unwrapCanonical(SchemaPreflightThinkingPart(value))
}
func lm_construct_thinking_part(value any) map[string]any {
	return unwrapCanonical(SchemaConstructThinkingPart(value))
}
func lm_serialize_thinking_part(value any) map[string]any {
	return unwrapCanonical(SchemaSerializeThinkingPart(value))
}
func lm_read_thinking_part(value any) map[string]any {
	return unwrapCanonical(SchemaReadThinkingPart(value))
}
func lm_retain_thinking_part(value map[string]any, source any) map[string]any {
	return unwrapCanonical(SchemaRetainThinkingPart(value, source))
}
func lm_serde_tool_call_part(value any) map[string]any {
	return unwrapCanonical(SchemaSerdeToolCallPart(value))
}
func lm_preflight_tool_call_part(value any) map[string]any {
	return unwrapCanonical(SchemaPreflightToolCallPart(value))
}
func lm_construct_tool_call_part(value any) map[string]any {
	return unwrapCanonical(SchemaConstructToolCallPart(value))
}
func lm_serialize_tool_call_part(value any) map[string]any {
	return unwrapCanonical(SchemaSerializeToolCallPart(value))
}
func lm_read_tool_call_part(value any) map[string]any {
	return unwrapCanonical(SchemaReadToolCallPart(value))
}
func lm_retain_tool_call_part(value map[string]any, source any) map[string]any {
	return unwrapCanonical(SchemaRetainToolCallPart(value, source))
}
func lm_serde_thinking_delta(value any) map[string]any {
	return unwrapCanonical(SchemaSerdeThinkingDelta(value))
}
func lm_preflight_thinking_delta(value any) map[string]any {
	return unwrapCanonical(SchemaPreflightThinkingDelta(value))
}
func lm_construct_thinking_delta(value any) map[string]any {
	return unwrapCanonical(SchemaConstructThinkingDelta(value))
}
func lm_serialize_thinking_delta(value any) map[string]any {
	return unwrapCanonical(SchemaSerializeThinkingDelta(value))
}
func lm_read_thinking_delta(value any) map[string]any {
	return unwrapCanonical(SchemaReadThinkingDelta(value))
}
func lm_retain_thinking_delta(value map[string]any, source any) map[string]any {
	return unwrapCanonical(SchemaRetainThinkingDelta(value, source))
}
func lm_serde_tool_call_delta(value any) map[string]any {
	return unwrapCanonical(SchemaSerdeToolCallDelta(value))
}
func lm_preflight_tool_call_delta(value any) map[string]any {
	return unwrapCanonical(SchemaPreflightToolCallDelta(value))
}
func lm_construct_tool_call_delta(value any) map[string]any {
	return unwrapCanonical(SchemaConstructToolCallDelta(value))
}
func lm_serialize_tool_call_delta(value any) map[string]any {
	return unwrapCanonical(SchemaSerializeToolCallDelta(value))
}
func lm_read_tool_call_delta(value any) map[string]any {
	return unwrapCanonical(SchemaReadToolCallDelta(value))
}
func lm_retain_tool_call_delta(value map[string]any, source any) map[string]any {
	return unwrapCanonical(SchemaRetainToolCallDelta(value, source))
}
func lm_serde_continuation_delta(value any) map[string]any {
	return unwrapCanonical(SchemaSerdeContinuationDelta(value))
}
func lm_preflight_continuation_delta(value any) map[string]any {
	return unwrapCanonical(SchemaPreflightContinuationDelta(value))
}
func lm_construct_continuation_delta(value any) map[string]any {
	return unwrapCanonical(SchemaConstructContinuationDelta(value))
}
func lm_serialize_continuation_delta(value any) map[string]any {
	return unwrapCanonical(SchemaSerializeContinuationDelta(value))
}
func lm_read_continuation_delta(value any) map[string]any {
	return unwrapCanonical(SchemaReadContinuationDelta(value))
}
func lm_retain_continuation_delta(value map[string]any, source any) map[string]any {
	return unwrapCanonical(SchemaRetainContinuationDelta(value, source))
}
func lm_serde_cache_info(value any) map[string]any {
	return unwrapCanonical(SchemaSerdeCacheInfo(value))
}
func lm_preflight_cache_info(value any) map[string]any {
	return unwrapCanonical(SchemaPreflightCacheInfo(value))
}
func lm_construct_cache_info(value any) map[string]any {
	return unwrapCanonical(SchemaConstructCacheInfo(value))
}
func lm_serialize_cache_info(value any) map[string]any {
	return unwrapCanonical(SchemaSerializeCacheInfo(value))
}
func lm_read_cache_info(value any) map[string]any { return unwrapCanonical(SchemaReadCacheInfo(value)) }
func lm_retain_cache_info(value map[string]any, source any) map[string]any {
	return unwrapCanonical(SchemaRetainCacheInfo(value, source))
}
func lm_serde_cache_page(value any) map[string]any {
	return unwrapCanonical(SchemaSerdeCachePage(value))
}
func lm_preflight_cache_page(value any) map[string]any {
	return unwrapCanonical(SchemaPreflightCachePage(value))
}
func lm_construct_cache_page(value any) map[string]any {
	return unwrapCanonical(SchemaConstructCachePage(value))
}
func lm_serialize_cache_page(value any) map[string]any {
	return unwrapCanonical(SchemaSerializeCachePage(value))
}
func lm_read_cache_page(value any) map[string]any { return unwrapCanonical(SchemaReadCachePage(value)) }
func lm_retain_cache_page(value map[string]any, source any) map[string]any {
	return unwrapCanonical(SchemaRetainCachePage(value, source))
}
func lm_serde_file_info(value any) map[string]any { return unwrapCanonical(SchemaSerdeFileInfo(value)) }
func lm_preflight_file_info(value any) map[string]any {
	return unwrapCanonical(SchemaPreflightFileInfo(value))
}
func lm_construct_file_info(value any) map[string]any {
	return unwrapCanonical(SchemaConstructFileInfo(value))
}
func lm_serialize_file_info(value any) map[string]any {
	return unwrapCanonical(SchemaSerializeFileInfo(value))
}
func lm_read_file_info(value any) map[string]any { return unwrapCanonical(SchemaReadFileInfo(value)) }
func lm_retain_file_info(value map[string]any, source any) map[string]any {
	return unwrapCanonical(SchemaRetainFileInfo(value, source))
}
func lm_serde_file_page(value any) map[string]any { return unwrapCanonical(SchemaSerdeFilePage(value)) }
func lm_preflight_file_page(value any) map[string]any {
	return unwrapCanonical(SchemaPreflightFilePage(value))
}
func lm_construct_file_page(value any) map[string]any {
	return unwrapCanonical(SchemaConstructFilePage(value))
}
func lm_serialize_file_page(value any) map[string]any {
	return unwrapCanonical(SchemaSerializeFilePage(value))
}
func lm_read_file_page(value any) map[string]any { return unwrapCanonical(SchemaReadFilePage(value)) }
func lm_retain_file_page(value map[string]any, source any) map[string]any {
	return unwrapCanonical(SchemaRetainFilePage(value, source))
}
func lm_serde_batch_job(value any) map[string]any { return unwrapCanonical(SchemaSerdeBatchJob(value)) }
func lm_preflight_batch_job(value any) map[string]any {
	return unwrapCanonical(SchemaPreflightBatchJob(value))
}
func lm_construct_batch_job(value any) map[string]any {
	return unwrapCanonical(SchemaConstructBatchJob(value))
}
func lm_serialize_batch_job(value any) map[string]any {
	return unwrapCanonical(SchemaSerializeBatchJob(value))
}
func lm_read_batch_job(value any) map[string]any { return unwrapCanonical(SchemaReadBatchJob(value)) }
func lm_retain_batch_job(value map[string]any, source any) map[string]any {
	return unwrapCanonical(SchemaRetainBatchJob(value, source))
}
func lm_serde_live_client_text(value any) map[string]any {
	return unwrapCanonical(SchemaSerdeLiveClientText(value))
}
func lm_preflight_live_client_text(value any) map[string]any {
	return unwrapCanonical(SchemaPreflightLiveClientText(value))
}
func lm_construct_live_client_text(value any) map[string]any {
	return unwrapCanonical(SchemaConstructLiveClientText(value))
}
func lm_serialize_live_client_text(value any) map[string]any {
	return unwrapCanonical(SchemaSerializeLiveClientText(value))
}
func lm_read_live_client_text(value any) map[string]any {
	return unwrapCanonical(SchemaReadLiveClientText(value))
}
func lm_retain_live_client_text(value map[string]any, source any) map[string]any {
	return unwrapCanonical(SchemaRetainLiveClientText(value, source))
}
func lm_serde_live_client_interrupt(value any) map[string]any {
	return unwrapCanonical(SchemaSerdeLiveClientInterrupt(value))
}
func lm_preflight_live_client_interrupt(value any) map[string]any {
	return unwrapCanonical(SchemaPreflightLiveClientInterrupt(value))
}
func lm_construct_live_client_interrupt(value any) map[string]any {
	return unwrapCanonical(SchemaConstructLiveClientInterrupt(value))
}
func lm_serialize_live_client_interrupt(value any) map[string]any {
	return unwrapCanonical(SchemaSerializeLiveClientInterrupt(value))
}
func lm_read_live_client_interrupt(value any) map[string]any {
	return unwrapCanonical(SchemaReadLiveClientInterrupt(value))
}
func lm_retain_live_client_interrupt(value map[string]any, source any) map[string]any {
	return unwrapCanonical(SchemaRetainLiveClientInterrupt(value, source))
}
func lm_serde_live_client_end_audio(value any) map[string]any {
	return unwrapCanonical(SchemaSerdeLiveClientEndAudio(value))
}
func lm_preflight_live_client_end_audio(value any) map[string]any {
	return unwrapCanonical(SchemaPreflightLiveClientEndAudio(value))
}
func lm_construct_live_client_end_audio(value any) map[string]any {
	return unwrapCanonical(SchemaConstructLiveClientEndAudio(value))
}
func lm_serialize_live_client_end_audio(value any) map[string]any {
	return unwrapCanonical(SchemaSerializeLiveClientEndAudio(value))
}
func lm_read_live_client_end_audio(value any) map[string]any {
	return unwrapCanonical(SchemaReadLiveClientEndAudio(value))
}
func lm_retain_live_client_end_audio(value map[string]any, source any) map[string]any {
	return unwrapCanonical(SchemaRetainLiveClientEndAudio(value, source))
}
func lm_serde_live_server_text(value any) map[string]any {
	return unwrapCanonical(SchemaSerdeLiveServerText(value))
}
func lm_preflight_live_server_text(value any) map[string]any {
	return unwrapCanonical(SchemaPreflightLiveServerText(value))
}
func lm_construct_live_server_text(value any) map[string]any {
	return unwrapCanonical(SchemaConstructLiveServerText(value))
}
func lm_serialize_live_server_text(value any) map[string]any {
	return unwrapCanonical(SchemaSerializeLiveServerText(value))
}
func lm_read_live_server_text(value any) map[string]any {
	return unwrapCanonical(SchemaReadLiveServerText(value))
}
func lm_retain_live_server_text(value map[string]any, source any) map[string]any {
	return unwrapCanonical(SchemaRetainLiveServerText(value, source))
}
func lm_serde_live_server_tool_call(value any) map[string]any {
	return unwrapCanonical(SchemaSerdeLiveServerToolCall(value))
}
func lm_preflight_live_server_tool_call(value any) map[string]any {
	return unwrapCanonical(SchemaPreflightLiveServerToolCall(value))
}
func lm_construct_live_server_tool_call(value any) map[string]any {
	return unwrapCanonical(SchemaConstructLiveServerToolCall(value))
}
func lm_serialize_live_server_tool_call(value any) map[string]any {
	return unwrapCanonical(SchemaSerializeLiveServerToolCall(value))
}
func lm_read_live_server_tool_call(value any) map[string]any {
	return unwrapCanonical(SchemaReadLiveServerToolCall(value))
}
func lm_retain_live_server_tool_call(value map[string]any, source any) map[string]any {
	return unwrapCanonical(SchemaRetainLiveServerToolCall(value, source))
}
func lm_serde_live_server_tool_call_delta(value any) map[string]any {
	return unwrapCanonical(SchemaSerdeLiveServerToolCallDelta(value))
}
func lm_preflight_live_server_tool_call_delta(value any) map[string]any {
	return unwrapCanonical(SchemaPreflightLiveServerToolCallDelta(value))
}
func lm_construct_live_server_tool_call_delta(value any) map[string]any {
	return unwrapCanonical(SchemaConstructLiveServerToolCallDelta(value))
}
func lm_serialize_live_server_tool_call_delta(value any) map[string]any {
	return unwrapCanonical(SchemaSerializeLiveServerToolCallDelta(value))
}
func lm_read_live_server_tool_call_delta(value any) map[string]any {
	return unwrapCanonical(SchemaReadLiveServerToolCallDelta(value))
}
func lm_retain_live_server_tool_call_delta(value map[string]any, source any) map[string]any {
	return unwrapCanonical(SchemaRetainLiveServerToolCallDelta(value, source))
}
func lm_serde_live_server_interrupted(value any) map[string]any {
	return unwrapCanonical(SchemaSerdeLiveServerInterrupted(value))
}
func lm_preflight_live_server_interrupted(value any) map[string]any {
	return unwrapCanonical(SchemaPreflightLiveServerInterrupted(value))
}
func lm_construct_live_server_interrupted(value any) map[string]any {
	return unwrapCanonical(SchemaConstructLiveServerInterrupted(value))
}
func lm_serialize_live_server_interrupted(value any) map[string]any {
	return unwrapCanonical(SchemaSerializeLiveServerInterrupted(value))
}
func lm_read_live_server_interrupted(value any) map[string]any {
	return unwrapCanonical(SchemaReadLiveServerInterrupted(value))
}
func lm_retain_live_server_interrupted(value map[string]any, source any) map[string]any {
	return unwrapCanonical(SchemaRetainLiveServerInterrupted(value, source))
}

// Public entry points whose complete constructor orchestration is now v2.
func lm_api_batch_job_done(value any) map[string]any {
	return unwrapCanonical(PublicBatchJobDone(value, canonicalBatchTerminalStatuses))
}
func lm_api_continuation_to_state(value any) map[string]any {
	return unwrapCanonical(PublicContinuationToState(value))
}
func lm_api_cached_prefix_id(value any) map[string]any {
	return unwrapCanonical(PublicCachedPrefixId(value, canonicalEffortBudgets))
}
func lm_api_cached_prefix_expires_at(value any) map[string]any {
	return unwrapCanonical(PublicCachedPrefixExpiresAt(value, canonicalEffortBudgets))
}
func lm_api_cached_prefix_cache_config(value any) map[string]any {
	return unwrapCanonical(PublicCachedPrefixCacheConfig(value, canonicalEffortBudgets))
}
func lm_api_cached_prefix_request(value any) map[string]any {
	return unwrapCanonical(PublicCachedPrefixRequest(value, canonicalEffortBudgets))
}
func lm_api_tool_call_info(value any) map[string]any {
	return unwrapCanonical(PublicToolCallInfo(value))
}
func lm_api_tool_call_info_from_part(value any) map[string]any {
	return unwrapCanonical(PublicToolCallInfoFromPart(value))
}
func lm_api_tool_call_info_to_part(value any) map[string]any {
	return unwrapCanonical(PublicToolCallInfoToPart(value))
}
func lm_api_tool_call_info_no_serialization(value any) map[string]any {
	return unwrapCanonical(PublicToolCallInfoNoSerialization(value))
}
func lm_api_factory_input(value any) map[string]any {
	return unwrapCanonical(PublicFactoryInput(value))
}
func lm_api_file_ready(value any) map[string]any { return unwrapCanonical(PublicFileReady(value)) }
func lm_api_text(value any) map[string]any       { return unwrapCanonical(PublicText(value)) }
func lm_api_thinking(value any) map[string]any   { return unwrapCanonical(PublicThinking(value)) }
func lm_api_tool_call(value any) map[string]any  { return unwrapCanonical(PublicToolCall(value)) }
func lm_serde_adaptation(value any) map[string]any {
	return unwrapCanonical(SchemaSerdeAdaptation(value))
}
func lm_preflight_adaptation(value any) map[string]any {
	return unwrapCanonical(SchemaPreflightAdaptation(value))
}
func lm_construct_adaptation(value any) map[string]any {
	return unwrapCanonical(SchemaConstructAdaptation(value))
}
func lm_serialize_adaptation(value any) map[string]any {
	return unwrapCanonical(SchemaSerializeAdaptation(value))
}
func lm_read_adaptation(value any) map[string]any {
	return unwrapCanonical(SchemaReadAdaptation(value))
}
func lm_retain_adaptation(value map[string]any, source any) map[string]any {
	return unwrapCanonical(SchemaRetainAdaptation(value, source))
}
func lm_serde_api_key_credential(value any) map[string]any {
	return unwrapCanonical(SchemaSerdeApiKeyCredential(value))
}
func lm_preflight_api_key_credential(value any) map[string]any {
	return unwrapCanonical(SchemaPreflightApiKeyCredential(value))
}
func lm_construct_api_key_credential(value any) map[string]any {
	return unwrapCanonical(SchemaConstructApiKeyCredential(value))
}
func lm_serialize_api_key_credential(value any) map[string]any {
	return unwrapCanonical(SchemaSerializeApiKeyCredential(value))
}
func lm_read_api_key_credential(value any) map[string]any {
	return unwrapCanonical(SchemaReadApiKeyCredential(value))
}
func lm_retain_api_key_credential(value map[string]any, source any) map[string]any {
	return unwrapCanonical(SchemaRetainApiKeyCredential(value, source))
}
func lm_serde_audio_delta(value any) map[string]any {
	return unwrapCanonical(SchemaSerdeAudioDelta(value))
}
func lm_preflight_audio_delta(value any) map[string]any {
	return unwrapCanonical(SchemaPreflightAudioDelta(value))
}
func lm_construct_audio_delta(value any) map[string]any {
	return unwrapCanonical(SchemaConstructAudioDelta(value))
}
func lm_serialize_audio_delta(value any) map[string]any {
	return unwrapCanonical(SchemaSerializeAudioDelta(value))
}
func lm_read_audio_delta(value any) map[string]any {
	return unwrapCanonical(SchemaReadAudioDelta(value))
}
func lm_retain_audio_delta(value map[string]any, source any) map[string]any {
	return unwrapCanonical(SchemaRetainAudioDelta(value, source))
}
func lm_serde_audio_part(value any) map[string]any {
	return unwrapCanonical(SchemaSerdeAudioPart(value))
}
func lm_preflight_audio_part(value any) map[string]any {
	return unwrapCanonical(SchemaPreflightAudioPart(value))
}
func lm_construct_audio_part(value any) map[string]any {
	return unwrapCanonical(SchemaConstructAudioPart(value))
}
func lm_serialize_audio_part(value any) map[string]any {
	return unwrapCanonical(SchemaSerializeAudioPart(value))
}
func lm_read_audio_part(value any) map[string]any { return unwrapCanonical(SchemaReadAudioPart(value)) }
func lm_retain_audio_part(value map[string]any, source any) map[string]any {
	return unwrapCanonical(SchemaRetainAudioPart(value, source))
}
func lm_serde_aws_credential(value any) map[string]any {
	return unwrapCanonical(SchemaSerdeAwsCredential(value))
}
func lm_preflight_aws_credential(value any) map[string]any {
	return unwrapCanonical(SchemaPreflightAwsCredential(value))
}
func lm_construct_aws_credential(value any) map[string]any {
	return unwrapCanonical(SchemaConstructAwsCredential(value))
}
func lm_serialize_aws_credential(value any) map[string]any {
	return unwrapCanonical(SchemaSerializeAwsCredential(value))
}
func lm_read_aws_credential(value any) map[string]any {
	return unwrapCanonical(SchemaReadAwsCredential(value))
}
func lm_retain_aws_credential(value map[string]any, source any) map[string]any {
	return unwrapCanonical(SchemaRetainAwsCredential(value, source))
}
func lm_serde_bearer_credential(value any) map[string]any {
	return unwrapCanonical(SchemaSerdeBearerCredential(value))
}
func lm_preflight_bearer_credential(value any) map[string]any {
	return unwrapCanonical(SchemaPreflightBearerCredential(value))
}
func lm_construct_bearer_credential(value any) map[string]any {
	return unwrapCanonical(SchemaConstructBearerCredential(value))
}
func lm_serialize_bearer_credential(value any) map[string]any {
	return unwrapCanonical(SchemaSerializeBearerCredential(value))
}
func lm_read_bearer_credential(value any) map[string]any {
	return unwrapCanonical(SchemaReadBearerCredential(value))
}
func lm_retain_bearer_credential(value map[string]any, source any) map[string]any {
	return unwrapCanonical(SchemaRetainBearerCredential(value, source))
}
func lm_serde_binary_part(value any) map[string]any {
	return unwrapCanonical(SchemaSerdeBinaryPart(value))
}
func lm_preflight_binary_part(value any) map[string]any {
	return unwrapCanonical(SchemaPreflightBinaryPart(value))
}
func lm_construct_binary_part(value any) map[string]any {
	return unwrapCanonical(SchemaConstructBinaryPart(value))
}
func lm_serialize_binary_part(value any) map[string]any {
	return unwrapCanonical(SchemaSerializeBinaryPart(value))
}
func lm_read_binary_part(value any) map[string]any {
	return unwrapCanonical(SchemaReadBinaryPart(value))
}
func lm_retain_binary_part(value map[string]any, source any) map[string]any {
	return unwrapCanonical(SchemaRetainBinaryPart(value, source))
}
func lm_serde_cache_config(value any) map[string]any {
	return unwrapCanonical(SchemaSerdeCacheConfig(value))
}
func lm_preflight_cache_config(value any) map[string]any {
	return unwrapCanonical(SchemaPreflightCacheConfig(value))
}
func lm_construct_cache_config(value any) map[string]any {
	return unwrapCanonical(SchemaConstructCacheConfig(value))
}
func lm_serialize_cache_config(value any) map[string]any {
	return unwrapCanonical(SchemaSerializeCacheConfig(value))
}
func lm_read_cache_config(value any) map[string]any {
	return unwrapCanonical(SchemaReadCacheConfig(value))
}
func lm_retain_cache_config(value map[string]any, source any) map[string]any {
	return unwrapCanonical(SchemaRetainCacheConfig(value, source))
}
func lm_serde_citation_delta(value any) map[string]any {
	return unwrapCanonical(SchemaSerdeCitationDelta(value))
}
func lm_preflight_citation_delta(value any) map[string]any {
	return unwrapCanonical(SchemaPreflightCitationDelta(value))
}
func lm_construct_citation_delta(value any) map[string]any {
	return unwrapCanonical(SchemaConstructCitationDelta(value))
}
func lm_serialize_citation_delta(value any) map[string]any {
	return unwrapCanonical(SchemaSerializeCitationDelta(value))
}
func lm_read_citation_delta(value any) map[string]any {
	return unwrapCanonical(SchemaReadCitationDelta(value))
}
func lm_retain_citation_delta(value map[string]any, source any) map[string]any {
	return unwrapCanonical(SchemaRetainCitationDelta(value, source))
}
func lm_serde_citation_part(value any) map[string]any {
	return unwrapCanonical(SchemaSerdeCitationPart(value))
}
func lm_preflight_citation_part(value any) map[string]any {
	return unwrapCanonical(SchemaPreflightCitationPart(value))
}
func lm_construct_citation_part(value any) map[string]any {
	return unwrapCanonical(SchemaConstructCitationPart(value))
}
func lm_serialize_citation_part(value any) map[string]any {
	return unwrapCanonical(SchemaSerializeCitationPart(value))
}
func lm_read_citation_part(value any) map[string]any {
	return unwrapCanonical(SchemaReadCitationPart(value))
}
func lm_retain_citation_part(value map[string]any, source any) map[string]any {
	return unwrapCanonical(SchemaRetainCitationPart(value, source))
}
func lm_serde_config(value any) map[string]any {
	return unwrapCanonical(SchemaSerdeConfig(value, canonicalEffortBudgets))
}
func lm_preflight_config(value any) map[string]any {
	return unwrapCanonical(SchemaPreflightConfig(value, canonicalEffortBudgets))
}
func lm_construct_config(value any) map[string]any {
	return unwrapCanonical(SchemaConstructConfig(value, canonicalEffortBudgets))
}
func lm_serialize_config(value any) map[string]any {
	return unwrapCanonical(SchemaSerializeConfig(value, canonicalEffortBudgets))
}
func lm_read_config(value any) map[string]any {
	return unwrapCanonical(SchemaReadConfig(value, canonicalEffortBudgets))
}
func lm_retain_config(value map[string]any, source any) map[string]any {
	return unwrapCanonical(SchemaRetainConfig(value, source, canonicalEffortBudgets))
}
func lm_serde_data_part(value any) map[string]any { return unwrapCanonical(SchemaSerdeDataPart(value)) }
func lm_preflight_data_part(value any) map[string]any {
	return unwrapCanonical(SchemaPreflightDataPart(value))
}
func lm_construct_data_part(value any) map[string]any {
	return unwrapCanonical(SchemaConstructDataPart(value))
}
func lm_serialize_data_part(value any) map[string]any {
	return unwrapCanonical(SchemaSerializeDataPart(value))
}
func lm_read_data_part(value any) map[string]any { return unwrapCanonical(SchemaReadDataPart(value)) }
func lm_retain_data_part(value map[string]any, source any) map[string]any {
	return unwrapCanonical(SchemaRetainDataPart(value, source))
}
func lm_serde_document_part(value any) map[string]any {
	return unwrapCanonical(SchemaSerdeDocumentPart(value))
}
func lm_preflight_document_part(value any) map[string]any {
	return unwrapCanonical(SchemaPreflightDocumentPart(value))
}
func lm_construct_document_part(value any) map[string]any {
	return unwrapCanonical(SchemaConstructDocumentPart(value))
}
func lm_serialize_document_part(value any) map[string]any {
	return unwrapCanonical(SchemaSerializeDocumentPart(value))
}
func lm_read_document_part(value any) map[string]any {
	return unwrapCanonical(SchemaReadDocumentPart(value))
}
func lm_retain_document_part(value map[string]any, source any) map[string]any {
	return unwrapCanonical(SchemaRetainDocumentPart(value, source))
}
func lm_serde_error_detail(value any) map[string]any {
	return unwrapCanonical(SchemaSerdeErrorDetail(value, canonicalRateLimitHeaders))
}
func lm_preflight_error_detail(value any) map[string]any {
	return unwrapCanonical(SchemaPreflightErrorDetail(value, canonicalRateLimitHeaders))
}
func lm_construct_error_detail(value any) map[string]any {
	return unwrapCanonical(SchemaConstructErrorDetail(value, canonicalRateLimitHeaders))
}
func lm_serialize_error_detail(value any) map[string]any {
	return unwrapCanonical(SchemaSerializeErrorDetail(value, canonicalRateLimitHeaders))
}
func lm_read_error_detail(value any) map[string]any {
	return unwrapCanonical(SchemaReadErrorDetail(value, canonicalRateLimitHeaders))
}
func lm_retain_error_detail(value map[string]any, source any) map[string]any {
	return unwrapCanonical(SchemaRetainErrorDetail(value, source, canonicalRateLimitHeaders))
}
func lm_serde_file_upload_request(value any) map[string]any {
	return unwrapCanonical(SchemaSerdeFileUploadRequest(value))
}
func lm_preflight_file_upload_request(value any) map[string]any {
	return unwrapCanonical(SchemaPreflightFileUploadRequest(value))
}
func lm_construct_file_upload_request(value any) map[string]any {
	return unwrapCanonical(SchemaConstructFileUploadRequest(value))
}
func lm_serialize_file_upload_request(value any) map[string]any {
	return unwrapCanonical(SchemaSerializeFileUploadRequest(value))
}
func lm_read_file_upload_request(value any) map[string]any {
	return unwrapCanonical(SchemaReadFileUploadRequest(value))
}
func lm_retain_file_upload_request(value map[string]any, source any) map[string]any {
	return unwrapCanonical(SchemaRetainFileUploadRequest(value, source))
}
func lm_serde_function_tool(value any) map[string]any {
	return unwrapCanonical(SchemaSerdeFunctionTool(value))
}
func lm_preflight_function_tool(value any) map[string]any {
	return unwrapCanonical(SchemaPreflightFunctionTool(value))
}
func lm_construct_function_tool(value any) map[string]any {
	return unwrapCanonical(SchemaConstructFunctionTool(value))
}
func lm_serialize_function_tool(value any) map[string]any {
	return unwrapCanonical(SchemaSerializeFunctionTool(value))
}
func lm_read_function_tool(value any) map[string]any {
	return unwrapCanonical(SchemaReadFunctionTool(value))
}
func lm_retain_function_tool(value map[string]any, source any) map[string]any {
	return unwrapCanonical(SchemaRetainFunctionTool(value, source))
}
func lm_serde_image_delta(value any) map[string]any {
	return unwrapCanonical(SchemaSerdeImageDelta(value))
}
func lm_preflight_image_delta(value any) map[string]any {
	return unwrapCanonical(SchemaPreflightImageDelta(value))
}
func lm_construct_image_delta(value any) map[string]any {
	return unwrapCanonical(SchemaConstructImageDelta(value))
}
func lm_serialize_image_delta(value any) map[string]any {
	return unwrapCanonical(SchemaSerializeImageDelta(value))
}
func lm_read_image_delta(value any) map[string]any {
	return unwrapCanonical(SchemaReadImageDelta(value))
}
func lm_retain_image_delta(value map[string]any, source any) map[string]any {
	return unwrapCanonical(SchemaRetainImageDelta(value, source))
}
func lm_serde_image_part(value any) map[string]any {
	return unwrapCanonical(SchemaSerdeImagePart(value))
}
func lm_preflight_image_part(value any) map[string]any {
	return unwrapCanonical(SchemaPreflightImagePart(value))
}
func lm_construct_image_part(value any) map[string]any {
	return unwrapCanonical(SchemaConstructImagePart(value))
}
func lm_serialize_image_part(value any) map[string]any {
	return unwrapCanonical(SchemaSerializeImagePart(value))
}
func lm_read_image_part(value any) map[string]any { return unwrapCanonical(SchemaReadImagePart(value)) }
func lm_retain_image_part(value map[string]any, source any) map[string]any {
	return unwrapCanonical(SchemaRetainImagePart(value, source))
}
func lm_serde_inference_model_info(value any) map[string]any {
	return unwrapCanonical(SchemaSerdeInferenceModelInfo(value))
}
func lm_preflight_inference_model_info(value any) map[string]any {
	return unwrapCanonical(SchemaPreflightInferenceModelInfo(value))
}
func lm_construct_inference_model_info(value any) map[string]any {
	return unwrapCanonical(SchemaConstructInferenceModelInfo(value))
}
func lm_serialize_inference_model_info(value any) map[string]any {
	return unwrapCanonical(SchemaSerializeInferenceModelInfo(value))
}
func lm_read_inference_model_info(value any) map[string]any {
	return unwrapCanonical(SchemaReadInferenceModelInfo(value))
}
func lm_retain_inference_model_info(value map[string]any, source any) map[string]any {
	return unwrapCanonical(SchemaRetainInferenceModelInfo(value, source))
}
func lm_serde_inference_pricing(value any) map[string]any {
	return unwrapCanonical(SchemaSerdeInferencePricing(value))
}
func lm_preflight_inference_pricing(value any) map[string]any {
	return unwrapCanonical(SchemaPreflightInferencePricing(value))
}
func lm_construct_inference_pricing(value any) map[string]any {
	return unwrapCanonical(SchemaConstructInferencePricing(value))
}
func lm_serialize_inference_pricing(value any) map[string]any {
	return unwrapCanonical(SchemaSerializeInferencePricing(value))
}
func lm_read_inference_pricing(value any) map[string]any {
	return unwrapCanonical(SchemaReadInferencePricing(value))
}
func lm_retain_inference_pricing(value map[string]any, source any) map[string]any {
	return unwrapCanonical(SchemaRetainInferencePricing(value, source))
}
func lm_serde_live_client_audio(value any) map[string]any {
	return unwrapCanonical(SchemaSerdeLiveClientAudio(value))
}
func lm_preflight_live_client_audio(value any) map[string]any {
	return unwrapCanonical(SchemaPreflightLiveClientAudio(value))
}
func lm_construct_live_client_audio(value any) map[string]any {
	return unwrapCanonical(SchemaConstructLiveClientAudio(value))
}
func lm_serialize_live_client_audio(value any) map[string]any {
	return unwrapCanonical(SchemaSerializeLiveClientAudio(value))
}
func lm_read_live_client_audio(value any) map[string]any {
	return unwrapCanonical(SchemaReadLiveClientAudio(value))
}
func lm_retain_live_client_audio(value map[string]any, source any) map[string]any {
	return unwrapCanonical(SchemaRetainLiveClientAudio(value, source))
}
func lm_serde_live_client_image(value any) map[string]any {
	return unwrapCanonical(SchemaSerdeLiveClientImage(value))
}
func lm_preflight_live_client_image(value any) map[string]any {
	return unwrapCanonical(SchemaPreflightLiveClientImage(value))
}
func lm_construct_live_client_image(value any) map[string]any {
	return unwrapCanonical(SchemaConstructLiveClientImage(value))
}
func lm_serialize_live_client_image(value any) map[string]any {
	return unwrapCanonical(SchemaSerializeLiveClientImage(value))
}
func lm_read_live_client_image(value any) map[string]any {
	return unwrapCanonical(SchemaReadLiveClientImage(value))
}
func lm_retain_live_client_image(value map[string]any, source any) map[string]any {
	return unwrapCanonical(SchemaRetainLiveClientImage(value, source))
}
func lm_serde_live_server_audio(value any) map[string]any {
	return unwrapCanonical(SchemaSerdeLiveServerAudio(value))
}
func lm_preflight_live_server_audio(value any) map[string]any {
	return unwrapCanonical(SchemaPreflightLiveServerAudio(value))
}
func lm_construct_live_server_audio(value any) map[string]any {
	return unwrapCanonical(SchemaConstructLiveServerAudio(value))
}
func lm_serialize_live_server_audio(value any) map[string]any {
	return unwrapCanonical(SchemaSerializeLiveServerAudio(value))
}
func lm_read_live_server_audio(value any) map[string]any {
	return unwrapCanonical(SchemaReadLiveServerAudio(value))
}
func lm_retain_live_server_audio(value map[string]any, source any) map[string]any {
	return unwrapCanonical(SchemaRetainLiveServerAudio(value, source))
}
func lm_serde_live_server_error(value any) map[string]any {
	return unwrapCanonical(SchemaSerdeLiveServerError(value, canonicalRateLimitHeaders))
}
func lm_preflight_live_server_error(value any) map[string]any {
	return unwrapCanonical(SchemaPreflightLiveServerError(value, canonicalRateLimitHeaders))
}
func lm_construct_live_server_error(value any) map[string]any {
	return unwrapCanonical(SchemaConstructLiveServerError(value, canonicalRateLimitHeaders))
}
func lm_serialize_live_server_error(value any) map[string]any {
	return unwrapCanonical(SchemaSerializeLiveServerError(value, canonicalRateLimitHeaders))
}
func lm_read_live_server_error(value any) map[string]any {
	return unwrapCanonical(SchemaReadLiveServerError(value, canonicalRateLimitHeaders))
}
func lm_retain_live_server_error(value map[string]any, source any) map[string]any {
	return unwrapCanonical(SchemaRetainLiveServerError(value, source, canonicalRateLimitHeaders))
}
func lm_serde_live_server_turn_end(value any) map[string]any {
	return unwrapCanonical(SchemaSerdeLiveServerTurnEnd(value))
}
func lm_preflight_live_server_turn_end(value any) map[string]any {
	return unwrapCanonical(SchemaPreflightLiveServerTurnEnd(value))
}
func lm_construct_live_server_turn_end(value any) map[string]any {
	return unwrapCanonical(SchemaConstructLiveServerTurnEnd(value))
}
func lm_serialize_live_server_turn_end(value any) map[string]any {
	return unwrapCanonical(SchemaSerializeLiveServerTurnEnd(value))
}
func lm_read_live_server_turn_end(value any) map[string]any {
	return unwrapCanonical(SchemaReadLiveServerTurnEnd(value))
}
func lm_retain_live_server_turn_end(value map[string]any, source any) map[string]any {
	return unwrapCanonical(SchemaRetainLiveServerTurnEnd(value, source))
}
func lm_serde_live_server_usage(value any) map[string]any {
	return unwrapCanonical(SchemaSerdeLiveServerUsage(value))
}
func lm_preflight_live_server_usage(value any) map[string]any {
	return unwrapCanonical(SchemaPreflightLiveServerUsage(value))
}
func lm_construct_live_server_usage(value any) map[string]any {
	return unwrapCanonical(SchemaConstructLiveServerUsage(value))
}
func lm_serialize_live_server_usage(value any) map[string]any {
	return unwrapCanonical(SchemaSerializeLiveServerUsage(value))
}
func lm_read_live_server_usage(value any) map[string]any {
	return unwrapCanonical(SchemaReadLiveServerUsage(value))
}
func lm_retain_live_server_usage(value map[string]any, source any) map[string]any {
	return unwrapCanonical(SchemaRetainLiveServerUsage(value, source))
}
func lm_serde_model_info(value any) map[string]any {
	return unwrapCanonical(SchemaSerdeModelInfo(value))
}
func lm_preflight_model_info(value any) map[string]any {
	return unwrapCanonical(SchemaPreflightModelInfo(value))
}
func lm_construct_model_info(value any) map[string]any {
	return unwrapCanonical(SchemaConstructModelInfo(value))
}
func lm_serialize_model_info(value any) map[string]any {
	return unwrapCanonical(SchemaSerializeModelInfo(value))
}
func lm_read_model_info(value any) map[string]any { return unwrapCanonical(SchemaReadModelInfo(value)) }
func lm_retain_model_info(value map[string]any, source any) map[string]any {
	return unwrapCanonical(SchemaRetainModelInfo(value, source))
}
func lm_serde_model_origin(value any) map[string]any {
	return unwrapCanonical(SchemaSerdeModelOrigin(value))
}
func lm_preflight_model_origin(value any) map[string]any {
	return unwrapCanonical(SchemaPreflightModelOrigin(value))
}
func lm_construct_model_origin(value any) map[string]any {
	return unwrapCanonical(SchemaConstructModelOrigin(value))
}
func lm_serialize_model_origin(value any) map[string]any {
	return unwrapCanonical(SchemaSerializeModelOrigin(value))
}
func lm_read_model_origin(value any) map[string]any {
	return unwrapCanonical(SchemaReadModelOrigin(value))
}
func lm_retain_model_origin(value map[string]any, source any) map[string]any {
	return unwrapCanonical(SchemaRetainModelOrigin(value, source))
}
func lm_serde_pricing_tier(value any) map[string]any {
	return unwrapCanonical(SchemaSerdePricingTier(value))
}
func lm_preflight_pricing_tier(value any) map[string]any {
	return unwrapCanonical(SchemaPreflightPricingTier(value))
}
func lm_construct_pricing_tier(value any) map[string]any {
	return unwrapCanonical(SchemaConstructPricingTier(value))
}
func lm_serialize_pricing_tier(value any) map[string]any {
	return unwrapCanonical(SchemaSerializePricingTier(value))
}
func lm_read_pricing_tier(value any) map[string]any {
	return unwrapCanonical(SchemaReadPricingTier(value))
}
func lm_retain_pricing_tier(value map[string]any, source any) map[string]any {
	return unwrapCanonical(SchemaRetainPricingTier(value, source))
}
func lm_serde_reasoning(value any) map[string]any {
	return unwrapCanonical(SchemaSerdeReasoning(value, canonicalEffortBudgets))
}
func lm_preflight_reasoning(value any) map[string]any {
	return unwrapCanonical(SchemaPreflightReasoning(value, canonicalEffortBudgets))
}
func lm_construct_reasoning(value any) map[string]any {
	return unwrapCanonical(SchemaConstructReasoning(value, canonicalEffortBudgets))
}
func lm_serialize_reasoning(value any) map[string]any {
	return unwrapCanonical(SchemaSerializeReasoning(value, canonicalEffortBudgets))
}
func lm_read_reasoning(value any) map[string]any {
	return unwrapCanonical(SchemaReadReasoning(value, canonicalEffortBudgets))
}
func lm_retain_reasoning(value map[string]any, source any) map[string]any {
	return unwrapCanonical(SchemaRetainReasoning(value, source, canonicalEffortBudgets))
}
func lm_serde_refusal_part(value any) map[string]any {
	return unwrapCanonical(SchemaSerdeRefusalPart(value))
}
func lm_preflight_refusal_part(value any) map[string]any {
	return unwrapCanonical(SchemaPreflightRefusalPart(value))
}
func lm_construct_refusal_part(value any) map[string]any {
	return unwrapCanonical(SchemaConstructRefusalPart(value))
}
func lm_serialize_refusal_part(value any) map[string]any {
	return unwrapCanonical(SchemaSerializeRefusalPart(value))
}
func lm_read_refusal_part(value any) map[string]any {
	return unwrapCanonical(SchemaReadRefusalPart(value))
}
func lm_retain_refusal_part(value map[string]any, source any) map[string]any {
	return unwrapCanonical(SchemaRetainRefusalPart(value, source))
}
func lm_serde_speech_generation_request(value any) map[string]any {
	return unwrapCanonical(SchemaSerdeSpeechGenerationRequest(value))
}
func lm_preflight_speech_generation_request(value any) map[string]any {
	return unwrapCanonical(SchemaPreflightSpeechGenerationRequest(value))
}
func lm_construct_speech_generation_request(value any) map[string]any {
	return unwrapCanonical(SchemaConstructSpeechGenerationRequest(value))
}
func lm_serialize_speech_generation_request(value any) map[string]any {
	return unwrapCanonical(SchemaSerializeSpeechGenerationRequest(value))
}
func lm_read_speech_generation_request(value any) map[string]any {
	return unwrapCanonical(SchemaReadSpeechGenerationRequest(value))
}
func lm_retain_speech_generation_request(value map[string]any, source any) map[string]any {
	return unwrapCanonical(SchemaRetainSpeechGenerationRequest(value, source))
}
func lm_serde_stream_end(value any) map[string]any {
	return unwrapCanonical(SchemaSerdeStreamEnd(value))
}
func lm_preflight_stream_end(value any) map[string]any {
	return unwrapCanonical(SchemaPreflightStreamEnd(value))
}
func lm_construct_stream_end(value any) map[string]any {
	return unwrapCanonical(SchemaConstructStreamEnd(value))
}
func lm_serialize_stream_end(value any) map[string]any {
	return unwrapCanonical(SchemaSerializeStreamEnd(value))
}
func lm_read_stream_end(value any) map[string]any { return unwrapCanonical(SchemaReadStreamEnd(value)) }
func lm_retain_stream_end(value map[string]any, source any) map[string]any {
	return unwrapCanonical(SchemaRetainStreamEnd(value, source))
}
func lm_serde_stream_error(value any) map[string]any {
	return unwrapCanonical(SchemaSerdeStreamError(value, canonicalRateLimitHeaders))
}
func lm_preflight_stream_error(value any) map[string]any {
	return unwrapCanonical(SchemaPreflightStreamError(value, canonicalRateLimitHeaders))
}
func lm_construct_stream_error(value any) map[string]any {
	return unwrapCanonical(SchemaConstructStreamError(value, canonicalRateLimitHeaders))
}
func lm_serialize_stream_error(value any) map[string]any {
	return unwrapCanonical(SchemaSerializeStreamError(value, canonicalRateLimitHeaders))
}
func lm_read_stream_error(value any) map[string]any {
	return unwrapCanonical(SchemaReadStreamError(value, canonicalRateLimitHeaders))
}
func lm_retain_stream_error(value map[string]any, source any) map[string]any {
	return unwrapCanonical(SchemaRetainStreamError(value, source, canonicalRateLimitHeaders))
}
func lm_serde_stream_start(value any) map[string]any {
	return unwrapCanonical(SchemaSerdeStreamStart(value))
}
func lm_preflight_stream_start(value any) map[string]any {
	return unwrapCanonical(SchemaPreflightStreamStart(value))
}
func lm_construct_stream_start(value any) map[string]any {
	return unwrapCanonical(SchemaConstructStreamStart(value))
}
func lm_serialize_stream_start(value any) map[string]any {
	return unwrapCanonical(SchemaSerializeStreamStart(value))
}
func lm_read_stream_start(value any) map[string]any {
	return unwrapCanonical(SchemaReadStreamStart(value))
}
func lm_retain_stream_start(value map[string]any, source any) map[string]any {
	return unwrapCanonical(SchemaRetainStreamStart(value, source))
}
func lm_serde_text_delta(value any) map[string]any {
	return unwrapCanonical(SchemaSerdeTextDelta(value))
}
func lm_preflight_text_delta(value any) map[string]any {
	return unwrapCanonical(SchemaPreflightTextDelta(value))
}
func lm_construct_text_delta(value any) map[string]any {
	return unwrapCanonical(SchemaConstructTextDelta(value))
}
func lm_serialize_text_delta(value any) map[string]any {
	return unwrapCanonical(SchemaSerializeTextDelta(value))
}
func lm_read_text_delta(value any) map[string]any { return unwrapCanonical(SchemaReadTextDelta(value)) }
func lm_retain_text_delta(value map[string]any, source any) map[string]any {
	return unwrapCanonical(SchemaRetainTextDelta(value, source))
}
func lm_serde_token_logprob(value any) map[string]any {
	return unwrapCanonical(SchemaSerdeTokenLogprob(value))
}
func lm_preflight_token_logprob(value any) map[string]any {
	return unwrapCanonical(SchemaPreflightTokenLogprob(value))
}
func lm_construct_token_logprob(value any) map[string]any {
	return unwrapCanonical(SchemaConstructTokenLogprob(value))
}
func lm_serialize_token_logprob(value any) map[string]any {
	return unwrapCanonical(SchemaSerializeTokenLogprob(value))
}
func lm_read_token_logprob(value any) map[string]any {
	return unwrapCanonical(SchemaReadTokenLogprob(value))
}
func lm_retain_token_logprob(value map[string]any, source any) map[string]any {
	return unwrapCanonical(SchemaRetainTokenLogprob(value, source))
}
func lm_serde_tool_choice(value any) map[string]any {
	return unwrapCanonical(SchemaSerdeToolChoice(value))
}
func lm_preflight_tool_choice(value any) map[string]any {
	return unwrapCanonical(SchemaPreflightToolChoice(value))
}
func lm_construct_tool_choice(value any) map[string]any {
	return unwrapCanonical(SchemaConstructToolChoice(value))
}
func lm_serialize_tool_choice(value any) map[string]any {
	return unwrapCanonical(SchemaSerializeToolChoice(value))
}
func lm_read_tool_choice(value any) map[string]any {
	return unwrapCanonical(SchemaReadToolChoice(value))
}
func lm_retain_tool_choice(value map[string]any, source any) map[string]any {
	return unwrapCanonical(SchemaRetainToolChoice(value, source))
}
func lm_serde_top_logprob(value any) map[string]any {
	return unwrapCanonical(SchemaSerdeTopLogprob(value))
}
func lm_preflight_top_logprob(value any) map[string]any {
	return unwrapCanonical(SchemaPreflightTopLogprob(value))
}
func lm_construct_top_logprob(value any) map[string]any {
	return unwrapCanonical(SchemaConstructTopLogprob(value))
}
func lm_serialize_top_logprob(value any) map[string]any {
	return unwrapCanonical(SchemaSerializeTopLogprob(value))
}
func lm_read_top_logprob(value any) map[string]any {
	return unwrapCanonical(SchemaReadTopLogprob(value))
}
func lm_retain_top_logprob(value map[string]any, source any) map[string]any {
	return unwrapCanonical(SchemaRetainTopLogprob(value, source))
}
func lm_serde_usage(value any) map[string]any { return unwrapCanonical(SchemaSerdeUsage(value)) }
func lm_preflight_usage(value any) map[string]any {
	return unwrapCanonical(SchemaPreflightUsage(value))
}
func lm_construct_usage(value any) map[string]any {
	return unwrapCanonical(SchemaConstructUsage(value))
}
func lm_serialize_usage(value any) map[string]any {
	return unwrapCanonical(SchemaSerializeUsage(value))
}
func lm_read_usage(value any) map[string]any { return unwrapCanonical(SchemaReadUsage(value)) }
func lm_retain_usage(value map[string]any, source any) map[string]any {
	return unwrapCanonical(SchemaRetainUsage(value, source))
}
func lm_serde_video_job(value any) map[string]any { return unwrapCanonical(SchemaSerdeVideoJob(value)) }
func lm_preflight_video_job(value any) map[string]any {
	return unwrapCanonical(SchemaPreflightVideoJob(value))
}
func lm_construct_video_job(value any) map[string]any {
	return unwrapCanonical(SchemaConstructVideoJob(value))
}
func lm_serialize_video_job(value any) map[string]any {
	return unwrapCanonical(SchemaSerializeVideoJob(value))
}
func lm_read_video_job(value any) map[string]any { return unwrapCanonical(SchemaReadVideoJob(value)) }
func lm_retain_video_job(value map[string]any, source any) map[string]any {
	return unwrapCanonical(SchemaRetainVideoJob(value, source))
}
func lm_serde_video_part(value any) map[string]any {
	return unwrapCanonical(SchemaSerdeVideoPart(value))
}
func lm_preflight_video_part(value any) map[string]any {
	return unwrapCanonical(SchemaPreflightVideoPart(value))
}
func lm_construct_video_part(value any) map[string]any {
	return unwrapCanonical(SchemaConstructVideoPart(value))
}
func lm_serialize_video_part(value any) map[string]any {
	return unwrapCanonical(SchemaSerializeVideoPart(value))
}
func lm_read_video_part(value any) map[string]any { return unwrapCanonical(SchemaReadVideoPart(value)) }
func lm_retain_video_part(value map[string]any, source any) map[string]any {
	return unwrapCanonical(SchemaRetainVideoPart(value, source))
}
func lm_api_citation(value any) map[string]any { return unwrapCanonical(PublicCitation(value)) }
func lm_api_data(value any) map[string]any     { return unwrapCanonical(PublicData(value)) }
func lm_api_estimate_cost(value any) map[string]any {
	return unwrapCanonical(PublicEstimateCostJson(value))
}
func lm_api_reasoning_is_off(value any) map[string]any {
	return unwrapCanonical(PublicReasoningIsOff(value, canonicalEffortBudgets))
}
func lm_api_refusal(value any) map[string]any { return unwrapCanonical(PublicRefusal(value)) }
func lm_api_video_job_done(value any) map[string]any {
	return unwrapCanonical(PublicVideoJobDone(value, canonicalVideoTerminalStatuses))
}
func lm_serde_batch_entry(value any) map[string]any {
	return unwrapCanonical(SchemaSerdeBatchEntry(value, canonicalRateLimitHeaders))
}
func lm_preflight_batch_entry(value any) map[string]any {
	return unwrapCanonical(SchemaPreflightBatchEntry(value, canonicalRateLimitHeaders))
}
func lm_construct_batch_entry(value any) map[string]any {
	return unwrapCanonical(SchemaConstructBatchEntry(value, canonicalRateLimitHeaders))
}
func lm_serialize_batch_entry(value any) map[string]any {
	return unwrapCanonical(SchemaSerializeBatchEntry(value, canonicalRateLimitHeaders))
}
func lm_read_batch_entry(value any) map[string]any {
	return unwrapCanonical(SchemaReadBatchEntry(value, canonicalRateLimitHeaders))
}
func lm_retain_batch_entry(value map[string]any, source any) map[string]any {
	return unwrapCanonical(SchemaRetainBatchEntry(value, source, canonicalRateLimitHeaders))
}
func lm_serde_batch_request(value any) map[string]any {
	return unwrapCanonical(SchemaSerdeBatchRequest(value, canonicalEffortBudgets))
}
func lm_preflight_batch_request(value any) map[string]any {
	return unwrapCanonical(SchemaPreflightBatchRequest(value, canonicalEffortBudgets))
}
func lm_construct_batch_request(value any) map[string]any {
	return unwrapCanonical(SchemaConstructBatchRequest(value, canonicalEffortBudgets))
}
func lm_serialize_batch_request(value any) map[string]any {
	return unwrapCanonical(SchemaSerializeBatchRequest(value, canonicalEffortBudgets))
}
func lm_read_batch_request(value any) map[string]any {
	return unwrapCanonical(SchemaReadBatchRequest(value, canonicalEffortBudgets))
}
func lm_retain_batch_request(value map[string]any, source any) map[string]any {
	return unwrapCanonical(SchemaRetainBatchRequest(value, source, canonicalEffortBudgets))
}
func lm_serde_cached_prefix(value any) map[string]any {
	return unwrapCanonical(SchemaSerdeCachedPrefix(value, canonicalEffortBudgets))
}
func lm_preflight_cached_prefix(value any) map[string]any {
	return unwrapCanonical(SchemaPreflightCachedPrefix(value, canonicalEffortBudgets))
}
func lm_construct_cached_prefix(value any) map[string]any {
	return unwrapCanonical(SchemaConstructCachedPrefix(value, canonicalEffortBudgets))
}
func lm_serialize_cached_prefix(value any) map[string]any {
	return unwrapCanonical(SchemaSerializeCachedPrefix(value, canonicalEffortBudgets))
}
func lm_read_cached_prefix(value any) map[string]any {
	return unwrapCanonical(SchemaReadCachedPrefix(value, canonicalEffortBudgets))
}
func lm_retain_cached_prefix(value map[string]any, source any) map[string]any {
	return unwrapCanonical(SchemaRetainCachedPrefix(value, source, canonicalEffortBudgets))
}
func lm_serde_credential(value any) map[string]any {
	return unwrapCanonical(SchemaSerdeCredential(value))
}
func lm_preflight_credential(value any) map[string]any {
	return unwrapCanonical(SchemaPreflightCredential(value))
}
func lm_construct_credential(value any) map[string]any {
	return unwrapCanonical(SchemaConstructCredential(value))
}
func lm_serialize_credential(value any) map[string]any {
	return unwrapCanonical(SchemaSerializeCredential(value))
}
func lm_read_credential(value any) map[string]any {
	return unwrapCanonical(SchemaReadCredential(value))
}
func lm_retain_credential(value map[string]any, source any) map[string]any {
	return unwrapCanonical(SchemaRetainCredential(value, source))
}
func lm_serde_delta(value any) map[string]any { return unwrapCanonical(SchemaSerdeDelta(value)) }
func lm_preflight_delta(value any) map[string]any {
	return unwrapCanonical(SchemaPreflightDelta(value))
}
func lm_construct_delta(value any) map[string]any {
	return unwrapCanonical(SchemaConstructDelta(value))
}
func lm_serialize_delta(value any) map[string]any {
	return unwrapCanonical(SchemaSerializeDelta(value))
}
func lm_read_delta(value any) map[string]any { return unwrapCanonical(SchemaReadDelta(value)) }
func lm_retain_delta(value map[string]any, source any) map[string]any {
	return unwrapCanonical(SchemaRetainDelta(value, source))
}
func lm_serde_image_generation_request(value any) map[string]any {
	return unwrapCanonical(SchemaSerdeImageGenerationRequest(value))
}
func lm_preflight_image_generation_request(value any) map[string]any {
	return unwrapCanonical(SchemaPreflightImageGenerationRequest(value))
}
func lm_construct_image_generation_request(value any) map[string]any {
	return unwrapCanonical(SchemaConstructImageGenerationRequest(value))
}
func lm_serialize_image_generation_request(value any) map[string]any {
	return unwrapCanonical(SchemaSerializeImageGenerationRequest(value))
}
func lm_read_image_generation_request(value any) map[string]any {
	return unwrapCanonical(SchemaReadImageGenerationRequest(value))
}
func lm_retain_image_generation_request(value map[string]any, source any) map[string]any {
	return unwrapCanonical(SchemaRetainImageGenerationRequest(value, source))
}
func lm_serde_image_generation_response(value any) map[string]any {
	return unwrapCanonical(SchemaSerdeImageGenerationResponse(value))
}
func lm_preflight_image_generation_response(value any) map[string]any {
	return unwrapCanonical(SchemaPreflightImageGenerationResponse(value))
}
func lm_construct_image_generation_response(value any) map[string]any {
	return unwrapCanonical(SchemaConstructImageGenerationResponse(value))
}
func lm_serialize_image_generation_response(value any) map[string]any {
	return unwrapCanonical(SchemaSerializeImageGenerationResponse(value))
}
func lm_read_image_generation_response(value any) map[string]any {
	return unwrapCanonical(SchemaReadImageGenerationResponse(value))
}
func lm_retain_image_generation_response(value map[string]any, source any) map[string]any {
	return unwrapCanonical(SchemaRetainImageGenerationResponse(value, source))
}
func lm_serde_live_client_event(value any) map[string]any {
	return unwrapCanonical(SchemaSerdeLiveClientEvent(value))
}
func lm_preflight_live_client_event(value any) map[string]any {
	return unwrapCanonical(SchemaPreflightLiveClientEvent(value))
}
func lm_construct_live_client_event(value any) map[string]any {
	return unwrapCanonical(SchemaConstructLiveClientEvent(value))
}
func lm_serialize_live_client_event(value any) map[string]any {
	return unwrapCanonical(SchemaSerializeLiveClientEvent(value))
}
func lm_read_live_client_event(value any) map[string]any {
	return unwrapCanonical(SchemaReadLiveClientEvent(value))
}
func lm_retain_live_client_event(value map[string]any, source any) map[string]any {
	return unwrapCanonical(SchemaRetainLiveClientEvent(value, source))
}
func lm_serde_live_client_tool_result(value any) map[string]any {
	return unwrapCanonical(SchemaSerdeLiveClientToolResult(value))
}
func lm_preflight_live_client_tool_result(value any) map[string]any {
	return unwrapCanonical(SchemaPreflightLiveClientToolResult(value))
}
func lm_construct_live_client_tool_result(value any) map[string]any {
	return unwrapCanonical(SchemaConstructLiveClientToolResult(value))
}
func lm_serialize_live_client_tool_result(value any) map[string]any {
	return unwrapCanonical(SchemaSerializeLiveClientToolResult(value))
}
func lm_read_live_client_tool_result(value any) map[string]any {
	return unwrapCanonical(SchemaReadLiveClientToolResult(value))
}
func lm_retain_live_client_tool_result(value map[string]any, source any) map[string]any {
	return unwrapCanonical(SchemaRetainLiveClientToolResult(value, source))
}
func lm_serde_live_client_turn(value any) map[string]any {
	return unwrapCanonical(SchemaSerdeLiveClientTurn(value))
}
func lm_preflight_live_client_turn(value any) map[string]any {
	return unwrapCanonical(SchemaPreflightLiveClientTurn(value))
}
func lm_construct_live_client_turn(value any) map[string]any {
	return unwrapCanonical(SchemaConstructLiveClientTurn(value))
}
func lm_serialize_live_client_turn(value any) map[string]any {
	return unwrapCanonical(SchemaSerializeLiveClientTurn(value))
}
func lm_read_live_client_turn(value any) map[string]any {
	return unwrapCanonical(SchemaReadLiveClientTurn(value))
}
func lm_retain_live_client_turn(value map[string]any, source any) map[string]any {
	return unwrapCanonical(SchemaRetainLiveClientTurn(value, source))
}
func lm_serde_live_config(value any) map[string]any {
	return unwrapCanonical(SchemaSerdeLiveConfig(value))
}
func lm_preflight_live_config(value any) map[string]any {
	return unwrapCanonical(SchemaPreflightLiveConfig(value))
}
func lm_construct_live_config(value any) map[string]any {
	return unwrapCanonical(SchemaConstructLiveConfig(value))
}
func lm_serialize_live_config(value any) map[string]any {
	return unwrapCanonical(SchemaSerializeLiveConfig(value))
}
func lm_read_live_config(value any) map[string]any {
	return unwrapCanonical(SchemaReadLiveConfig(value))
}
func lm_retain_live_config(value map[string]any, source any) map[string]any {
	return unwrapCanonical(SchemaRetainLiveConfig(value, source))
}
func lm_serde_live_server_event(value any) map[string]any {
	return unwrapCanonical(SchemaSerdeLiveServerEvent(value, canonicalRateLimitHeaders))
}
func lm_preflight_live_server_event(value any) map[string]any {
	return unwrapCanonical(SchemaPreflightLiveServerEvent(value, canonicalRateLimitHeaders))
}
func lm_construct_live_server_event(value any) map[string]any {
	return unwrapCanonical(SchemaConstructLiveServerEvent(value, canonicalRateLimitHeaders))
}
func lm_serialize_live_server_event(value any) map[string]any {
	return unwrapCanonical(SchemaSerializeLiveServerEvent(value, canonicalRateLimitHeaders))
}
func lm_read_live_server_event(value any) map[string]any {
	return unwrapCanonical(SchemaReadLiveServerEvent(value, canonicalRateLimitHeaders))
}
func lm_retain_live_server_event(value map[string]any, source any) map[string]any {
	return unwrapCanonical(SchemaRetainLiveServerEvent(value, source, canonicalRateLimitHeaders))
}
func lm_serde_message(value any) map[string]any { return unwrapCanonical(SchemaSerdeMessage(value)) }
func lm_preflight_message(value any) map[string]any {
	return unwrapCanonical(SchemaPreflightMessage(value))
}
func lm_construct_message(value any) map[string]any {
	return unwrapCanonical(SchemaConstructMessage(value))
}
func lm_serialize_message(value any) map[string]any {
	return unwrapCanonical(SchemaSerializeMessage(value))
}
func lm_read_message(value any) map[string]any { return unwrapCanonical(SchemaReadMessage(value)) }
func lm_retain_message(value map[string]any, source any) map[string]any {
	return unwrapCanonical(SchemaRetainMessage(value, source))
}
func lm_serde_part(value any) map[string]any     { return unwrapCanonical(SchemaSerdePart(value)) }
func lm_preflight_part(value any) map[string]any { return unwrapCanonical(SchemaPreflightPart(value)) }
func lm_construct_part(value any) map[string]any { return unwrapCanonical(SchemaConstructPart(value)) }
func lm_serialize_part(value any) map[string]any { return unwrapCanonical(SchemaSerializePart(value)) }
func lm_read_part(value any) map[string]any      { return unwrapCanonical(SchemaReadPart(value)) }
func lm_retain_part(value map[string]any, source any) map[string]any {
	return unwrapCanonical(SchemaRetainPart(value, source))
}
func lm_serde_request(value any) map[string]any {
	return unwrapCanonical(SchemaSerdeRequest(value, canonicalEffortBudgets))
}
func lm_preflight_request(value any) map[string]any {
	return unwrapCanonical(SchemaPreflightRequest(value, canonicalEffortBudgets))
}
func lm_construct_request(value any) map[string]any {
	return unwrapCanonical(SchemaConstructRequest(value, canonicalEffortBudgets))
}
func lm_serialize_request(value any) map[string]any {
	return unwrapCanonical(SchemaSerializeRequest(value, canonicalEffortBudgets))
}
func lm_read_request(value any) map[string]any {
	return unwrapCanonical(SchemaReadRequest(value, canonicalEffortBudgets))
}
func lm_retain_request(value map[string]any, source any) map[string]any {
	return unwrapCanonical(SchemaRetainRequest(value, source, canonicalEffortBudgets))
}
func lm_serde_response(value any) map[string]any { return unwrapCanonical(SchemaSerdeResponse(value)) }
func lm_preflight_response(value any) map[string]any {
	return unwrapCanonical(SchemaPreflightResponse(value))
}
func lm_construct_response(value any) map[string]any {
	return unwrapCanonical(SchemaConstructResponse(value))
}
func lm_serialize_response(value any) map[string]any {
	return unwrapCanonical(SchemaSerializeResponse(value))
}
func lm_read_response(value any) map[string]any { return unwrapCanonical(SchemaReadResponse(value)) }
func lm_retain_response(value map[string]any, source any) map[string]any {
	return unwrapCanonical(SchemaRetainResponse(value, source))
}
func lm_serde_response_with_data(value any) map[string]any {
	return unwrapCanonical(SchemaSerdeResponseWithData(value))
}
func lm_preflight_response_with_data(value any) map[string]any {
	return unwrapCanonical(SchemaPreflightResponseWithData(value))
}
func lm_construct_response_with_data(value any) map[string]any {
	return unwrapCanonical(SchemaConstructResponseWithData(value))
}
func lm_serialize_response_with_data(value any) map[string]any {
	return unwrapCanonical(SchemaSerializeResponseWithData(value))
}
func lm_read_response_with_data(value any) map[string]any {
	return unwrapCanonical(SchemaReadResponseWithData(value))
}
func lm_retain_response_with_data(value map[string]any, source any) map[string]any {
	return unwrapCanonical(SchemaRetainResponseWithData(value, source))
}
func lm_serde_speech_generation_response(value any) map[string]any {
	return unwrapCanonical(SchemaSerdeSpeechGenerationResponse(value))
}
func lm_preflight_speech_generation_response(value any) map[string]any {
	return unwrapCanonical(SchemaPreflightSpeechGenerationResponse(value))
}
func lm_construct_speech_generation_response(value any) map[string]any {
	return unwrapCanonical(SchemaConstructSpeechGenerationResponse(value))
}
func lm_serialize_speech_generation_response(value any) map[string]any {
	return unwrapCanonical(SchemaSerializeSpeechGenerationResponse(value))
}
func lm_read_speech_generation_response(value any) map[string]any {
	return unwrapCanonical(SchemaReadSpeechGenerationResponse(value))
}
func lm_retain_speech_generation_response(value map[string]any, source any) map[string]any {
	return unwrapCanonical(SchemaRetainSpeechGenerationResponse(value, source))
}
func lm_serde_stream_delta(value any) map[string]any {
	return unwrapCanonical(SchemaSerdeStreamDelta(value))
}
func lm_preflight_stream_delta(value any) map[string]any {
	return unwrapCanonical(SchemaPreflightStreamDelta(value))
}
func lm_construct_stream_delta(value any) map[string]any {
	return unwrapCanonical(SchemaConstructStreamDelta(value))
}
func lm_serialize_stream_delta(value any) map[string]any {
	return unwrapCanonical(SchemaSerializeStreamDelta(value))
}
func lm_read_stream_delta(value any) map[string]any {
	return unwrapCanonical(SchemaReadStreamDelta(value))
}
func lm_retain_stream_delta(value map[string]any, source any) map[string]any {
	return unwrapCanonical(SchemaRetainStreamDelta(value, source))
}
func lm_serde_stream_event(value any) map[string]any {
	return unwrapCanonical(SchemaSerdeStreamEvent(value, canonicalRateLimitHeaders))
}
func lm_preflight_stream_event(value any) map[string]any {
	return unwrapCanonical(SchemaPreflightStreamEvent(value, canonicalRateLimitHeaders))
}
func lm_construct_stream_event(value any) map[string]any {
	return unwrapCanonical(SchemaConstructStreamEvent(value, canonicalRateLimitHeaders))
}
func lm_serialize_stream_event(value any) map[string]any {
	return unwrapCanonical(SchemaSerializeStreamEvent(value, canonicalRateLimitHeaders))
}
func lm_read_stream_event(value any) map[string]any {
	return unwrapCanonical(SchemaReadStreamEvent(value, canonicalRateLimitHeaders))
}
func lm_retain_stream_event(value map[string]any, source any) map[string]any {
	return unwrapCanonical(SchemaRetainStreamEvent(value, source, canonicalRateLimitHeaders))
}
func lm_serde_tool(value any) map[string]any     { return unwrapCanonical(SchemaSerdeTool(value)) }
func lm_preflight_tool(value any) map[string]any { return unwrapCanonical(SchemaPreflightTool(value)) }
func lm_construct_tool(value any) map[string]any { return unwrapCanonical(SchemaConstructTool(value)) }
func lm_serialize_tool(value any) map[string]any { return unwrapCanonical(SchemaSerializeTool(value)) }
func lm_read_tool(value any) map[string]any      { return unwrapCanonical(SchemaReadTool(value)) }
func lm_retain_tool(value map[string]any, source any) map[string]any {
	return unwrapCanonical(SchemaRetainTool(value, source))
}
func lm_serde_tool_result_part(value any) map[string]any {
	return unwrapCanonical(SchemaSerdeToolResultPart(value))
}
func lm_preflight_tool_result_part(value any) map[string]any {
	return unwrapCanonical(SchemaPreflightToolResultPart(value))
}
func lm_construct_tool_result_part(value any) map[string]any {
	return unwrapCanonical(SchemaConstructToolResultPart(value))
}
func lm_serialize_tool_result_part(value any) map[string]any {
	return unwrapCanonical(SchemaSerializeToolResultPart(value))
}
func lm_read_tool_result_part(value any) map[string]any {
	return unwrapCanonical(SchemaReadToolResultPart(value))
}
func lm_retain_tool_result_part(value map[string]any, source any) map[string]any {
	return unwrapCanonical(SchemaRetainToolResultPart(value, source))
}
func lm_serde_video_generation_request(value any) map[string]any {
	return unwrapCanonical(SchemaSerdeVideoGenerationRequest(value))
}
func lm_preflight_video_generation_request(value any) map[string]any {
	return unwrapCanonical(SchemaPreflightVideoGenerationRequest(value))
}
func lm_construct_video_generation_request(value any) map[string]any {
	return unwrapCanonical(SchemaConstructVideoGenerationRequest(value))
}
func lm_serialize_video_generation_request(value any) map[string]any {
	return unwrapCanonical(SchemaSerializeVideoGenerationRequest(value))
}
func lm_read_video_generation_request(value any) map[string]any {
	return unwrapCanonical(SchemaReadVideoGenerationRequest(value))
}
func lm_retain_video_generation_request(value map[string]any, source any) map[string]any {
	return unwrapCanonical(SchemaRetainVideoGenerationRequest(value, source))
}

func lm_normalize_system(value any) any     { return unwrapCanonical(CanonicalNormalizeSystem(value)) }
func lm_api_tool_choice_name(value any) any { return unwrapCanonical(PublicToolChoiceName(value)) }
func lm_api_tool_choice_from_tools(value any) map[string]any {
	return unwrapCanonical(PublicToolChoiceFromTools(value))
}
func lm_api_content_part(value any) map[string]any { return unwrapCanonical(PublicContentPart(value)) }
func lm_api_content(value any) *[]any              { out := unwrapCanonical(PublicContent(value)); return &out }
func lm_api_message(role string, value any) map[string]any {
	return unwrapCanonical(PublicMessage(role, value))
}
func lm_api_user_message(value any) map[string]any { return unwrapCanonical(PublicUserMessage(value)) }
func lm_api_assistant_message(value any) map[string]any {
	return unwrapCanonical(PublicAssistantMessage(value))
}
func lm_api_developer_message(value any) map[string]any {
	return unwrapCanonical(PublicDeveloperMessage(value))
}
func lm_api_tool_result(value any) map[string]any  { return unwrapCanonical(PublicToolResult(value)) }
func lm_api_tool_message(value any) map[string]any { return unwrapCanonical(PublicToolMessage(value)) }
func lm_api_system(value any) map[string]any       { return unwrapCanonical(PublicSystem(value)) }
func lm_api_message_text(value any) map[string]any { return unwrapCanonical(PublicMessageText(value)) }
func lm_api_message_parts_of(value any) map[string]any {
	return unwrapCanonical(PublicMessagePartsOf(value))
}
func lm_api_message_first(value any) map[string]any {
	return unwrapCanonical(PublicMessageFirst(value))
}
func lm_api_response_text(value any) map[string]any {
	return unwrapCanonical(PublicResponseText(value))
}
func lm_api_response_tool_calls(value any) map[string]any {
	return unwrapCanonical(PublicResponseToolCalls(value))
}
func lm_api_response_citations(value any) map[string]any {
	return unwrapCanonical(PublicResponseCitations(value))
}
func lm_api_response_parse_json(value any) map[string]any {
	return unwrapCanonical(PublicResponseParseJson(value))
}
func lm_api_response_json(value any) map[string]any {
	return unwrapCanonical(PublicResponseJson(value))
}
func lm_api_response_data(value any) map[string]any {
	return unwrapCanonical(PublicResponseData(value))
}
func lm_api_response_probabilities(value any) map[string]any {
	return unwrapCanonical(PublicResponseProbabilities(value))
}
func lm_api_response_method(value any) map[string]any {
	return unwrapCanonical(PublicResponseMethod(value))
}
func lm_api_batch_entry_ok(value any) map[string]any {
	return unwrapCanonical(PublicBatchEntryOk(value, canonicalRateLimitHeaders))
}
func lm_serde_normalize(kind string, value any) map[string]any {
	return unwrapCanonical(CanonicalNormalize(kind, value, canonicalEffortBudgets, canonicalRateLimitHeaders))
}

func lm_api_response_expected(value any) map[string]any {
	return unwrapCanonical(PublicResponseExpected(value))
}

var mediaMIMETables = MediaMIMETables{
	Types:      routingStringMap(rt_table("media_mime_types")),
	Suffixes:   routingStringMap(rt_table("media_mime_suffixes")),
	Encodings:  routingStringMap(rt_table("media_mime_encodings")),
	Parameters: routingStringMap(rt_table("media_mime_parameter_schemes")),
}

func lm_api_image(value any) map[string]any {
	return unwrapCanonical(PublicImage(value, mediaMIMETables))
}
func lm_api_audio(value any) map[string]any {
	return unwrapCanonical(PublicAudio(value, mediaMIMETables))
}
func lm_api_video(value any) map[string]any {
	return unwrapCanonical(PublicVideo(value, mediaMIMETables))
}
func lm_api_document(value any) map[string]any {
	return unwrapCanonical(PublicDocument(value, mediaMIMETables))
}
func lm_api_binary(value any) map[string]any {
	return unwrapCanonical(PublicBinary(value, mediaMIMETables))
}

// SDK policy values use checked schema functions without entering canonical dispatch.
func lm_construct_endpoint_support(value any) map[string]any {
	return unwrapCanonical(SchemaConstructEndpointSupport(value))
}
func lm_read_endpoint_support(value any) map[string]any {
	return unwrapCanonical(SchemaReadEndpointSupport(value))
}
func lm_serialize_endpoint_support(value any) map[string]any {
	return unwrapCanonical(SchemaSerializeEndpointSupport(value))
}
func lm_construct_host_setting(value any) map[string]any {
	return unwrapCanonical(SchemaConstructHostSetting(value))
}
func lm_read_host_setting(value any) map[string]any {
	return unwrapCanonical(SchemaReadHostSetting(value))
}
func lm_serialize_host_setting(value any) map[string]any {
	return unwrapCanonical(SchemaSerializeHostSetting(value))
}
func lm_construct_host_spec(value any) map[string]any {
	return unwrapCanonical(SchemaConstructHostSpec(value))
}
func lm_read_host_spec(value any) map[string]any { return unwrapCanonical(SchemaReadHostSpec(value)) }
func lm_serialize_host_spec(value any) map[string]any {
	return unwrapCanonical(SchemaSerializeHostSpec(value))
}
func lm_construct_access_policy(value any) map[string]any {
	return unwrapCanonical(SchemaConstructAccessPolicy(value))
}
func lm_read_access_policy(value any) map[string]any {
	return unwrapCanonical(SchemaReadAccessPolicy(value))
}
func lm_serialize_access_policy(value any) map[string]any {
	return unwrapCanonical(SchemaSerializeAccessPolicy(value))
}
