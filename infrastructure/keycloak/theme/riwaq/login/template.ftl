<#import "parts.ftl" as parts>
<#-- The frame of every page. Pages of the base theme call the same macro, so they get the frame as well. -->
<#macro registrationLayout bodyClass="" displayInfo=false displayMessage=true displayRequiredFields=false>
<#assign rtl = realm.internationalizationEnabled && locale.rtl>
<#assign hint = msg("hint." + pageId)>
<#assign organization = msg("riwaqOrganization")>
<#assign support = msg("riwaqSupport")>
<!DOCTYPE html>
<html lang="${lang}" dir="${rtl?then("rtl", "ltr")}">
<head>
  <meta charset="utf-8">
  <meta name="viewport" content="width=device-width, initial-scale=1">
  <meta name="robots" content="noindex, nofollow">
  <meta name="color-scheme" content="light">
  <title>${msg("pageTitle")}</title>
  <link rel="icon" type="image/svg+xml" href="${url.resourcesPath}/img/riwaq-mark-dark.svg">
  <link rel="preload" as="font" type="font/woff2" crossorigin href="${url.resourcesPath}/css/readex-pro-${rtl?then("arabic", "latin")}.woff2">
  <#list properties.styles?split(" ") as style><link rel="stylesheet" href="${url.resourcesPath}/${style}"></#list>
  <script type="importmap">{"imports": {"rfc4648": "${url.resourcesCommonPath}/vendor/rfc4648/rfc4648.js"}}</script>
  <#if scripts??><#list scripts as script><script src="${script}"></script></#list></#if>
  <script type="module" src="${url.resourcesPath}/js/riwaq.js"></script>
  <script type="module">
    <#outputformat "JavaScript">
    import { startSessionPolling<#if authenticationSession??>, checkAuthSession</#if> } from ${(url.resourcesPath + "/js/authChecker.js")?c};
    startSessionPolling(${url.ssoLoginInOtherTabsUrl?c});
    <#if authenticationSession??>checkAuthSession(${authenticationSession.authSessionIdHash?c});</#if>
    </#outputformat>
  </script>
</head>
<body data-page="${pageId}">
  <div class="page">
    <div class="column">
      <header>
        <span class="brand"><img src="${url.resourcesPath}/img/riwaq-mark-dark.svg" alt="" width="36" height="36"><span>${msg("brand")}</span></span>
        <#if realm.internationalizationEnabled && locale.supported?size gt 1>
          <nav aria-label="${msg("languages")}">
            <#list locale.supported as l><#if l.languageTag != locale.currentLanguageTag><a class="language" href="${l.url}" lang="${l.languageTag}" hreflang="${l.languageTag}"><i class="i i-languages" aria-hidden="true"></i><span>${msg("language." + l.languageTag)}</span></a></#if></#list>
          </nav>
        </#if>
      </header>
      <img class="banner" src="${url.resourcesPath}/img/arcade-wide.svg" alt="">
      <main id="kc-content">
        <#nested "before">
        <h1 id="kc-page-title"><#nested "header"></h1>
        <#if hint != "hint." + pageId><p class="hint">${hint}</p></#if>
        <#nested "hint">
        <#if auth?has_content && auth.showUsername() && !auth.showResetCredentials()>
          <#nested "show-username">
          <p class="account"><bdi id="kc-attempted-username" dir="ltr">${auth.attemptedUsername}</bdi> <a id="reset-login" href="${url.loginRestartFlowUrl}">${msg("useAnotherAccount")}</a></p>
        </#if>
        <#if displayMessage && message?has_content && (message.type != "warning" || (hint == "hint." + pageId && !isAppInitiatedAction??))><#-- A warning only explains the page, as the hint does. -->
          <@parts.alert tone=(message.type == "error")?then("bad", (message.type == "success")?then("ok", (message.type == "warning")?then("warn", "info"))) title=kcSanitize(message.summary)?no_esc />
        </#if>
        <#nested "form">
        <#if auth?has_content && auth.showTryAnotherWayLink()>
          <form action="${url.loginAction}" method="post" class="another"><button class="button quiet" type="submit" name="tryAnotherWay" value="on" id="try-another-way">${msg("doTryAnotherWay")}</button></form>
        </#if>
        <#nested "socialProviders">
        <#if displayInfo><div class="info"><#nested "info"></div></#if>
      </main>
      <footer>
        <span><#if organization != "riwaqOrganization"><bdi>${organization}</bdi></#if></span>
        <#if support?contains("@")><a href="mailto:${support?url}">${msg("getHelp")}</a></#if>
      </footer>
    </div>
    <aside aria-hidden="true"><p>${msg("slogan")}</p></aside>
  </div>
</body>
</html>
</#macro>
