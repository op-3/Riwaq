<#import "template.ftl" as layout>
<#import "parts.ftl" as parts>
<#-- Keycloak's own account pages are switched off, so nothing links to them. -->
<#assign target = "">
<#if !skipLink??>
  <#if pageRedirectUri?has_content><#assign target = pageRedirectUri>
  <#elseif actionUri?has_content><#assign target = actionUri>
  <#elseif (client.baseUrl)?has_content && (client.clientId!"") != "account"><#assign target = client.baseUrl></#if>
</#if>
<@layout.registrationLayout displayMessage=false; section>
<#if section == "before"><#if requiredActions??><@parts.tile icon="i-user-check" /><#else><@parts.tile icon="i-circle-check" tone="ok" /></#if>
<#elseif section == "header"><#if messageHeader??>${kcSanitize(msg(messageHeader))?no_esc}<#else>${kcSanitize(message.summary)?no_esc}</#if>
<#elseif section == "form">
  <div id="kc-info-message">
    <#if messageHeader?? && msg(messageHeader) != message.summary><p class="hint">${kcSanitize(message.summary)?no_esc}</p></#if>
    <#if requiredActions??>
      <p class="hint">${msg("youWill")}</p>
      <ol class="steps"><#list requiredActions as a><li>${msg("requiredAction." + a)}</li></#list></ol>
    </#if>
    <#if target?has_content><a class="button primary" href="${target}">${(actionUri?has_content && !pageRedirectUri?has_content)?then(msg("doContinue"), msg("backToApplication"))}</a>
    <#else><p class="hint">${msg("closePage")}</p></#if>
  </div>
</#if>
</@layout.registrationLayout>
