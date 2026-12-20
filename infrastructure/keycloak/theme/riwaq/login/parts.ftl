<#-- Pieces that several pages use. -->
<#macro field name label type="text" value="" autocomplete="" errors=[] autofocus=false ltr=true inputmode="" invalidOnly=false>
  <#local keys = errors?has_content?then(errors, [name])>
  <#local bad = false>
  <#list keys as k><#if messagesPerField.existsError(k)><#local bad = true></#if></#list>
  <#local message = (!invalidOnly && messagesPerField.existsError(name))?then(messagesPerField.get(name), "")>
  <div class="group">
    <label for="${name}" class="label">${label}</label>
    <div class="${(type == "password")?then("with-eye", "")}">
      <input id="${name}" name="${name}" type="${type}" class="input" value="${value}" <#if autocomplete?has_content>autocomplete="${autocomplete}"</#if> <#if inputmode?has_content>inputmode="${inputmode}"</#if>
        <#if ltr>dir="ltr"<#else>dir="auto"</#if> <#if autofocus>autofocus</#if> <#if bad>aria-invalid="true"</#if> <#if message?has_content>aria-describedby="${name}-error"</#if>>
      <#if type == "password">
        <button class="eye" type="button" aria-label="${msg("showPassword")}" aria-controls="${name}" data-password-toggle
          data-icon-show="i i-eye" data-icon-hide="i i-eye-off" data-label-show="${msg("showPassword")}" data-label-hide="${msg("hidePassword")}"><i class="i i-eye" aria-hidden="true"></i></button>
      </#if>
    </div>
    <#if message?has_content><span id="${name}-error" class="field-error" aria-live="polite">${kcSanitize(message)?no_esc}</span></#if>
  </div>
</#macro>

<#macro alert tone title text="">
  <div class="alert ${tone}" role="${(tone == "bad")?then("alert", "status")}">
    <i class="i ${(tone == "ok")?then("i-circle-check", "i-circle-alert")}" aria-hidden="true"></i>
    <div><strong>${title}</strong><#if text?has_content><span>${text}</span></#if></div>
  </div>
</#macro>

<#macro tile icon tone="lav"><span class="tile ${tone}"><i class="i ${icon}" aria-hidden="true"></i></span></#macro>

<#-- App-initiated actions may be cancelled, required ones may not. -->
<#macro submit label name="login" id="kc-submit">
  <div class="buttons">
    <button class="button primary" type="submit" name="${name}" id="${id}" value="true">${label}</button>
    <#if isAppInitiatedAction??><button class="button quiet" type="submit" name="cancel-aia" value="true" formnovalidate>${msg("doCancel")}</button></#if>
  </div>
</#macro>
