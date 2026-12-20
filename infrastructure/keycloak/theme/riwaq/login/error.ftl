<#import "template.ftl" as layout>
<#-- A connected app that the person may not use, or that needs a second step they have not set up. Keycloak only
     says that the sign-in failed, with the words it uses for a wrong password; here they would be misleading. -->
<#assign refused = client?? && client.attributes?? && (client.attributes["riwaq.connected"]!"") == "true" && message.summary == msg("invalidUserMessage")>
<@layout.registrationLayout displayMessage=false; section>
<#if section == "header"><#if refused>${msg("appRefusedTitle", client.name!client.clientId)}<#else>${msg("errorTitle")}</#if>
<#elseif section == "form">
  <div id="kc-error-message">
    <p class="hint"><#if refused>${msg("appRefused")}<#else>${kcSanitize(message.summary)?no_esc}</#if></p>
    <#if !skipLink?? && (client.baseUrl)?has_content && (client.clientId!"") != "account"><a id="backToApplication" class="button primary" href="${client.baseUrl}">${msg("backToApplication")}</a></#if>
    <#if traceId??><p class="reference">${msg("traceIdSupportMessage", traceId)}</p></#if>
  </div>
</#if>
</@layout.registrationLayout>
